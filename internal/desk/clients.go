package desk

import (
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"code-review-agent/internal/repository"
	wire "code-review-agent/internal/reviewwire"
)

func (a *App) clients(_ *http.Request) (any, error) {
	list, err := query(a.db, `SELECT id,name,enabled,last_seen,platform,group_name,note,catalog,enabled AND last_seen>=unixepoch()-30 AS online,
 enabled AND length(password_hash)!=64 AS needs_pairing,
 directory_api,remote_api,conversation_api,pair_version,enabled AND saved_password IS NOT NULL AS password_saved,
 (SELECT id FROM tasks WHERE client_id=c.id AND state='running') AS current_task FROM clients c ORDER BY group_name,id`)
	if err != nil {
		return nil, err
	}
	for _, item := range list {
		item["catalog"] = json.RawMessage(item["catalog"].(string))
	}
	return list, nil
}

func (a *App) clientGroups(_ *http.Request) (any, error) {
	groups, err := query(a.db, `SELECT name FROM client_groups ORDER BY name='未分组' DESC,name`)
	return row{"groups": groups}, err
}
func validGroup(name string) bool {
	return text(name, 120) && !strings.ContainsAny(name, "\r\n\x00") && name != "全部分组"
}
func (a *App) createClientGroup(r *http.Request) (any, error) {
	var v struct{ Name string }
	if err := decode(r, &v); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(v.Name)
	if !validGroup(name) {
		return nil, invalid("请输入有效分组名，最多 120 字节，不能使用「全部分组」")
	}
	result, err := a.db.Exec(`INSERT INTO client_groups(name) VALUES(?) ON CONFLICT(name) DO NOTHING`, name)
	if err != nil {
		return nil, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, invalid("分组已存在")
	}
	return row{"name": name}, nil
}

// The list and worker endpoints never expose the recoverable credential.
// Earlier releases kept only a derived key. Allow the user to supply the
// matching password without rotating that key or interrupting an active run.
func (a *App) clientPassword(r *http.Request) (any, error) {
	var v struct{ Password string }
	if err := decode(r, &v); err != nil {
		return nil, err
	}
	var supplied string
	if v.Password != "" {
		if !validClientPassword(v.Password) {
			return nil, invalid("连接密码格式无效")
		}
		supplied = wire.Tag(wire.Key(v.Password, a.workerSalt))
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	var tag string
	var saved []byte
	if err := a.db.QueryRow(`SELECT password_hash,saved_password FROM clients WHERE id=? AND enabled=1 AND length(password_hash)=64`, id(r)).Scan(&tag, &saved); err != nil {
		return nil, invalid("客户端已撤销或需要重新配对")
	}
	if supplied != "" {
		if subtle.ConstantTimeCompare([]byte(tag), []byte(supplied)) != 1 {
			return nil, invalid("原密码不匹配，未更改现有连接")
		}
		data, err := a.protectClientPassword([]byte(v.Password), []byte(tag), false)
		if err != nil {
			return nil, err
		}
		return true, changed(a.db.Exec(`UPDATE clients SET saved_password=? WHERE id=?`, data, id(r)))
	}
	if len(saved) == 0 {
		return nil, invalid("旧配对未保存原密码，请先补录")
	}
	data, err := a.protectClientPassword(saved, []byte(tag), true)
	if err != nil {
		return nil, invalid("当前系统用户无法解密，请补录原密码")
	}
	defer clear(data)
	return row{"password": string(data)}, nil
}

func validClientPassword(password string) bool {
	return text(password, 256) && len(password) >= 8 && !strings.ContainsAny(password, "\x00\r\n")
}

type pairing struct{ Action, Group, Note, Password string }

func (a *App) newClient(r *http.Request) (any, error) { return a.manageClient(r, 0) }
func (a *App) clientState(r *http.Request) (any, error) {
	if id(r) <= 0 {
		return nil, invalid("无效客户端")
	}
	return a.manageClient(r, id(r))
}
func (a *App) manageClient(r *http.Request, cid int64) (any, error) {
	var p pairing
	if decode(r, &p) != nil || len(p.Note) > 600 {
		return nil, invalid("分组或备注无效")
	}
	p.Group = strings.TrimSpace(p.Group)
	if p.Group == "" {
		p.Group = "未分组"
	} else if !validGroup(p.Group) {
		return nil, invalid("分组名称无效")
	}
	var key, tag string
	if cid == 0 || p.Action == "pair" {
		if !validClientPassword(p.Password) {
			return nil, invalid("请设置至少 8 位连接密码")
		}
		key = wire.Key(p.Password, a.workerSalt)
		tag = wire.Tag(key)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if cid > 0 && p.Action == "edit" {
		return true, changed(a.db.Exec(`UPDATE clients SET group_name=?,note=? WHERE id=?`, p.Group, p.Note, cid))
	}
	if cid > 0 && p.Action == "kick" {
		if err := changed(a.db.Exec(`UPDATE clients SET enabled=0,last_seen=0,pairing_key='',password_hash=x'',catalog='[]',saved_password=NULL,pair_version=pair_version+1 WHERE id=?`, cid)); err != nil {
			return nil, err
		}
		return true, a.disconnectLocked(cid, "客户端已被移除")
	}
	if key == "" {
		return nil, invalid("客户端操作无效")
	}
	var used bool
	if err := a.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM clients WHERE password_hash=? UNION ALL SELECT 1 FROM retired_worker_tags WHERE tag=?)`, tag, tag).Scan(&used); err != nil {
		return nil, err
	}
	if used {
		return nil, invalid("此连接密码已使用，请为每个客户端生成独立的新密码")
	}
	saved, err := a.protectClientPassword([]byte(p.Password), []byte(tag), false)
	if err != nil {
		return nil, err
	}
	if cid == 0 {
		if err := a.db.QueryRow(`INSERT INTO clients(pairing_key,password_hash,group_name,note,saved_password) VALUES(?,?,?,?,?) RETURNING id`, key, tag, p.Group, p.Note, saved).Scan(&cid); err != nil {
			return nil, err
		}
	} else {
		if err := changed(a.db.Exec(`UPDATE clients SET enabled=1,last_seen=0,pairing_key=?,password_hash=?,catalog='[]',saved_password=?,pair_version=pair_version+1 WHERE id=?`, key, tag, saved, cid)); err != nil {
			return nil, err
		}
		if err := a.disconnectLocked(cid, "客户端已重新配对"); err != nil {
			return nil, err
		}
	}
	return row{"id": cid}, nil
}

type projectBinding struct {
	CheckID              string       `json:"check_id"`
	Team                 *agentPolicy `json:"team"`
	Name, Source, Branch string
	ClientID             int64  `json:"client_id"`
	Type                 string `json:"source_type"`
}

func (a *App) bindProject(r *http.Request) (any, error) {
	var b projectBinding
	if decode(r, &b) != nil || id(r) <= 0 {
		return nil, invalid("项目绑定无效")
	}
	return a.saveProject(id(r), b)
}
func (a *App) saveProject(pid int64, p projectBinding) (any, error) {
	p.Source, p.Branch = strings.TrimSpace(p.Source), strings.TrimSpace(p.Branch)
	if p.ClientID <= 0 || !text(p.Source, 1024) || (p.Type != "local" && p.Type != "git") || p.Type == "local" && p.Branch != "" {
		return nil, invalid("请选择客户端和项目来源")
	}
	if p.Type == "git" {
		if !text(p.Branch, 200) || !repository.Valid(p.Source, p.Branch) {
			return nil, invalid("Git 仓库地址或扫描分支无效：请填写 HTTPS 仓库地址或客户端本机仓库目录，并填写合法分支名")
		}
	}
	directory := p.CheckID != ""
	a.mu.Lock()
	defer a.mu.Unlock()
	if directory {
		q := a.checks[p.ClientID]
		if p.Type != "local" || q == nil || q.status != "ok" || q.check.ID != p.CheckID || q.check.Path != p.Source || time.Now().After(q.expires) {
			return nil, invalid("请先测试当前客户端的项目目录")
		}
	}
	err := transaction(a.db, func(tx *sql.Tx) error {
		var catalog string
		var supported, remote, conversation bool
		if err := tx.QueryRow(`SELECT catalog,directory_api,remote_api,conversation_api FROM clients WHERE enabled AND id=? AND last_seen>=unixepoch()-30`, p.ClientID).Scan(&catalog, &supported, &remote, &conversation); err != nil {
			return invalid("请先上线客户端")
		}
		if p.Type == "git" {
			if !remote || !conversation {
				return invalid("请更新并重启客户端后再绑定服务端指定的 Git 项目")
			}
		} else if directory {
			if !supported {
				return invalid("请更新客户端后重新测试")
			}
		} else {
			var sources []wire.Source
			if err := json.Unmarshal([]byte(catalog), &sources); err != nil {
				return err
			}
			if !slices.Contains(sources, wire.Source{Name: p.Source, Type: p.Type, Branch: p.Branch}) {
				return invalid("客户端未提供此本地目录来源，请先测试目录")
			}
		}
		if pid == 0 {
			if err := tx.QueryRow(`INSERT INTO projects(id,name,source,branch,source_type,client_id,directory) VALUES(`+nextRecordID("projects")+`,?,?,?,?,?,?) RETURNING id`, p.Name, p.Source, p.Branch, p.Type, p.ClientID, directory).Scan(&pid); err != nil {
				return err
			}
			if p.Team != nil {
				return p.Team.save(tx, pid)
			}
			return nil
		}
		return changed(tx.Exec(`UPDATE projects SET source=?,branch=?,source_type=?,client_id=?,directory=?,cursor='',sync_error='',interval=0,schedule_minutes=0,next_schedule=0,schedule_error='',auto_update=0,infinite=0,ci_hash=NULL WHERE id=? AND NOT EXISTS(SELECT 1 FROM tasks WHERE project_id=? AND state IN ('queued','running'))`, p.Source, p.Branch, p.Type, p.ClientID, directory, pid, pid))
	})
	if err == nil && directory {
		a.clearCheckLocked(p.ClientID)
	}
	return row{"id": pid}, err
}
