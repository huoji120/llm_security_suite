package desk

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

var guardianTables = map[string]string{
	"assets":       "guardian_assets",
	"risks":        "guardian_risks",
	"endpoints":    "guardian_endpoints",
	"tools":        "guardian_tools",
	"tasks":        "guardian_tasks",
	"alerts":       "guardian_alerts",
	"memory":       "guardian_memory",
	"forum_topics": "guardian_forum_topics",
	"forum_posts":  "guardian_forum_posts",
}

type guardianRequest struct {
	Kind      string          `json:"kind"`
	Action    string          `json:"action"`
	ID        int64           `json:"id"`
	ProjectID int64           `json:"project_id"`
	IDs       []int64         `json:"ids"`
	Data      json.RawMessage `json:"data"`
}

type gAsset struct {
	Name, Endpoint, Service, Version, Owner, Notes string
	OS                                             string `json:"os"`
	MAC                                            string `json:"mac"`
	Ports                                          string `json:"ports"`
	ServiceList                                    string `json:"service_list"`
	Acknowledged                                   bool   `json:"acknowledged"`
}
type gRisk struct {
	Title, Asset, Severity, Advisory, Evidence, Status string
}
type gEndpoint struct {
	Name, Address, OS, Version, Ports, Status, Notes string
	MAC                                              string `json:"mac"`
	Services                                         string `json:"services"`
	Acknowledged                                     bool   `json:"acknowledged"`
}

func normalizeMAC(s string) (string, bool) {
	raw := strings.ToUpper(strings.TrimSpace(s))
	if raw == "" {
		return "", true
	}
	digits := strings.NewReplacer(":", "", "-", "", " ", "").Replace(raw)
	if len(digits) != 12 {
		return "", false
	}
	out := make([]byte, 0, 17)
	for i := 0; i < len(digits); i += 2 {
		if i > 0 {
			out = append(out, ':')
		}
		out = append(out, digits[i:i+2]...)
	}
	for _, c := range out {
		if c != ':' && (c < '0' || c > '9') && (c < 'A' || c > 'F') {
			return "", false
		}
	}
	return string(out), true
}

func guardianMACOwner(tx *sql.Tx, project int64, mac string, skipTable string, skipID int64) (string, int64, error) {
	var table string
	var id int64
	err := tx.QueryRow(`SELECT 'guardian_assets',id FROM guardian_assets WHERE project_id=? AND mac=? AND (?!='guardian_assets' OR id!=?)
UNION ALL SELECT 'guardian_endpoints',id FROM guardian_endpoints WHERE project_id=? AND mac=? AND (?!='guardian_endpoints' OR id!=?) LIMIT 1`,
		project, mac, skipTable, skipID, project, mac, skipTable, skipID).Scan(&table, &id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, nil
	}
	return table, id, err
}

type gTool struct {
	Name, Description, Params, Version, State string
}
type gTask struct {
	Name, Kind, Scope, State, Notes string
	IntervalMinutes                 int `json:"interval_minutes"`
}
type gAlert struct {
	Kind, Asset, Target, Message string
	Acknowledged                 bool
}
type gMemory struct {
	Title, Body, Source string
}
type gTopic struct {
	Title, Body, Author string
	Pinned, Locked      bool
}
type gPost struct {
	TopicID int64 `json:"topic_id"`
	Author  string
	Body    string
}

func gbool(b bool) int {
	if b {
		return 1
	}
	return 0
}

func decodeGuardianData(raw json.RawMessage, dst any) error {
	if len(raw) == 0 {
		return invalid("缺少内容")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return invalid("提交内容格式无效")
	}
	if err := d.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return invalid("提交内容包含多余数据")
	}
	return nil
}

func (a *App) guardianState(_ *http.Request) (any, error) {
	assets, err := query(a.db, `SELECT * FROM guardian_assets ORDER BY updated DESC,id DESC`)
	if err != nil {
		return nil, err
	}
	risks, err := query(a.db, `SELECT * FROM guardian_risks ORDER BY CASE severity WHEN 'critical' THEN 0 WHEN 'high' THEN 1 WHEN 'medium' THEN 2 WHEN 'low' THEN 3 ELSE 4 END,id DESC`)
	if err != nil {
		return nil, err
	}
	endpoints, err := query(a.db, `SELECT * FROM guardian_endpoints WHERE source='agent' ORDER BY updated DESC,id DESC`)
	if err != nil {
		return nil, err
	}
	tools, err := query(a.db, `SELECT * FROM guardian_tools ORDER BY updated DESC,id DESC`)
	if err != nil {
		return nil, err
	}
	tasks, err := query(a.db, `SELECT * FROM guardian_tasks ORDER BY updated DESC,id DESC`)
	if err != nil {
		return nil, err
	}
	alerts, err := query(a.db, `SELECT * FROM guardian_alerts ORDER BY acknowledged ASC,occurred DESC,id DESC`)
	if err != nil {
		return nil, err
	}
	memory, err := query(a.db, `SELECT * FROM guardian_memory ORDER BY updated DESC,id DESC`)
	if err != nil {
		return nil, err
	}
	topics, err := query(a.db, `SELECT t.*,(SELECT count(*) FROM guardian_forum_posts p WHERE p.topic_id=t.id) AS replies,
 coalesce((SELECT max(created) FROM guardian_forum_posts p WHERE p.topic_id=t.id),t.created) AS last_activity
 FROM guardian_forum_topics t ORDER BY t.pinned DESC,last_activity DESC,t.id DESC`)
	if err != nil {
		return nil, err
	}
	posts, err := query(a.db, `SELECT p.*,t.project_id AS project_id FROM guardian_forum_posts p JOIN guardian_forum_topics t ON t.id=p.topic_id ORDER BY p.id`)
	if err != nil {
		return nil, err
	}
	networks, err := query(a.db, `SELECT p.id,p.name,p.source AS scope,p.model_id,p.agents,p.agent_models,p.minutes,p.tokens,p.calls_limit,p.client_id,
 coalesce(c.name,'') AS client_name,coalesce(c.last_seen,0) AS client_seen,coalesce(c.enabled,0) AS client_enabled,
 coalesce(m.name,'') AS model_name
 FROM projects p LEFT JOIN clients c ON c.id=p.client_id LEFT JOIN models m ON m.id=p.model_id
 WHERE p.source_type='network' ORDER BY p.id DESC`)
	if err != nil {
		return nil, err
	}
	scanTasks, err := query(a.db, `SELECT t.id,t.project_id,p.name AS network,t.state,t.used,t.tokens,t.calls_used,t.calls_limit,t.created,t.started,t.finished,t.detail
 FROM tasks t JOIN projects p ON p.id=t.project_id WHERE p.source_type='network' AND t.module='guardian' ORDER BY t.id DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	approvals, err := query(a.db, `SELECT a.*,coalesce(p.name,'') AS network,coalesce(t.state,'') AS task_state,coalesce(t.project_id,0) AS project_id
 FROM guardian_approvals a LEFT JOIN tasks t ON t.id=a.task_id LEFT JOIN projects p ON p.id=t.project_id
 ORDER BY CASE a.status WHEN 'pending' THEN 0 ELSE 1 END,a.id DESC`)
	if err != nil {
		return nil, err
	}
	clients, err := query(a.db, `SELECT id,name,enabled,last_seen,remote_api,conversation_api,
 (enabled=1 AND last_seen>=unixepoch()-30) AS online FROM clients WHERE enabled=1 ORDER BY name`)
	if err != nil {
		return nil, err
	}
	models, err := query(a.db, `SELECT id,name FROM models ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	return row{"assets": assets, "risks": risks, "endpoints": endpoints, "tools": tools, "tasks": tasks, "alerts": alerts, "memory": memory, "topics": topics, "posts": posts,
		"networks": networks, "scan_tasks": scanTasks, "approvals": approvals, "clients": clients, "models": models}, nil
}

func (a *App) guardianMutate(r *http.Request) (any, error) {
	var req guardianRequest
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if req.Kind == "networks" {
		return a.guardianNetwork(req)
	}
	if req.Kind == "approvals" {
		if req.Action == "delete" {
			if req.ProjectID <= 0 || (req.ID != 0 && len(req.IDs) != 0) {
				return nil, invalid("请选择一个内网及要删除的审批记录")
			}
			return a.guardianDelete(req.Kind, "guardian_approvals", req.ID, req.IDs, req.ProjectID)
		}
		return a.guardianDecision(req)
	}
	table, ok := guardianTables[req.Kind]
	if !ok {
		return nil, invalid("不支持的内网评估类型")
	}
	switch req.Action {
	case "delete":
		return a.guardianDelete(req.Kind, table, req.ID, req.IDs, req.ProjectID)
	case "run":
		if req.Kind != "tasks" || req.ID <= 0 {
			return nil, invalid("任务参数无效")
		}
		return true, changed(a.db.Exec(`UPDATE guardian_tasks SET last_run=unixepoch(),
 next_run=CASE WHEN interval_minutes>0 THEN unixepoch()+interval_minutes*60 ELSE NULL END, updated=unixepoch() WHERE id=?`, req.ID))
	case "pin", "lock":
		if req.Kind != "forum_topics" || req.ID <= 0 {
			return nil, invalid("主题参数无效")
		}
		var v struct {
			Pinned bool `json:"pinned"`
			Locked bool `json:"locked"`
		}
		if err := decodeGuardianData(req.Data, &v); err != nil {
			return nil, err
		}
		field := "pinned"
		val := gbool(v.Pinned)
		if req.Action == "lock" {
			field, val = "locked", gbool(v.Locked)
		}
		return true, changed(a.db.Exec(`UPDATE guardian_forum_topics SET `+field+`=?,updated=unixepoch() WHERE id=?`, val, req.ID))
	case "ack":
		if req.Kind == "assets" || req.Kind == "endpoints" {
			ids := req.IDs
			if len(ids) == 0 && req.ID > 0 {
				ids = []int64{req.ID}
			}
			if len(ids) == 0 {
				return nil, invalid("资产/终端参数无效")
			}
			var v struct {
				Acknowledged bool `json:"acknowledged"`
			}
			if err := decodeGuardianData(req.Data, &v); err != nil {
				return nil, err
			}
			return true, a.guardianAcknowledge(req.ProjectID, table, ids, v.Acknowledged)
		}
		if req.ID <= 0 || (req.Kind != "alerts" && req.Kind != "risks") {
			return nil, invalid("告警/风险参数无效")
		}
		var v struct {
			Acknowledged bool `json:"acknowledged"`
		}
		if err := decodeGuardianData(req.Data, &v); err != nil {
			return nil, err
		}
		table := "guardian_alerts"
		if req.Kind == "risks" {
			table = "guardian_risks"
		}
		where := "id=?"
		args := []any{gbool(v.Acknowledged), req.ID}
		if req.ProjectID > 0 {
			where += " AND project_id=?"
			args = append(args, req.ProjectID)
		}
		return true, changed(a.db.Exec(`UPDATE `+table+` SET acknowledged=? WHERE `+where, args...))
	case "save", "":
		return a.guardianSave(req.Kind, table, req.ID, req.ProjectID, req.Data)
	default:
		return nil, invalid("不支持的操作")
	}
}

func (a *App) guardianAcknowledge(projectID int64, table string, ids []int64, acknowledged bool) error {
	return transaction(a.db, func(tx *sql.Tx) error {
		for _, v := range ids {
			if v <= 0 {
				return invalid("编号无效")
			}
			where := "id=?"
			args := []any{gbool(acknowledged), v}
			if projectID > 0 {
				where += " AND project_id=?"
				args = append(args, projectID)
			}
			if err := changed(tx.Exec(`UPDATE `+table+` SET acknowledged=? WHERE `+where, args...)); err != nil {
				return err
			}
		}
		return nil
	})
}

func (a *App) guardianDelete(kind, table string, id int64, ids []int64, requestedProject int64) (any, error) {
	all := ids
	if len(all) == 0 && id > 0 {
		all = []int64{id}
	}
	if len(all) == 0 || len(all) > 500 {
		return nil, invalid("请选择要删除的记录")
	}
	seen := map[int64]bool{}
	for _, v := range all {
		if v <= 0 || seen[v] {
			return nil, invalid("编号无效或重复")
		}
		seen[v] = true
	}
	count := int64(0)
	var maxDeleted int64
	err := transaction(a.db, func(tx *sql.Tx) error {
		for _, v := range all {
			if kind == "forum_topics" {
				var maxPost int64
				if err := tx.QueryRow(`SELECT coalesce(max(id),0) FROM guardian_forum_posts WHERE topic_id=?`, v).Scan(&maxPost); err != nil {
					return err
				}
				if maxPost > 0 {
					if _, err := tx.Exec(`INSERT INTO deleted_ids(kind,highest) VALUES('guardian_forum_posts',?) ON CONFLICT(kind) DO UPDATE SET highest=max(highest,excluded.highest)`, maxPost); err != nil {
						return err
					}
				}
				if _, err := tx.Exec(`DELETE FROM guardian_forum_posts WHERE topic_id=?`, v); err != nil {
					return err
				}
			}
			where := "id=?"
			args := []any{v}
			if requestedProject > 0 {
				switch kind {
				case "assets", "risks", "endpoints", "alerts", "memory", "forum_topics":
					where += " AND project_id=?"
					args = append(args, requestedProject)
				case "approvals":
					where += " AND task_id IN (SELECT id FROM tasks WHERE project_id=? AND module='guardian')"
					args = append(args, requestedProject)
				case "forum_posts":
					where += " AND topic_id IN (SELECT id FROM guardian_forum_topics WHERE project_id=?)"
					args = append(args, requestedProject)
				}
			}
			res, err := tx.Exec(`DELETE FROM `+table+` WHERE `+where, args...)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			if n == 0 {
				return invalid("记录不存在或已删除")
			}
			count += n
			if v > maxDeleted {
				maxDeleted = v
			}
		}
		if maxDeleted > 0 {
			if _, err := tx.Exec(`INSERT INTO deleted_ids(kind,highest) VALUES(?,?) ON CONFLICT(kind) DO UPDATE SET highest=max(highest,excluded.highest)`, table, maxDeleted); err != nil {
				return err
			}
		}
		return nil
	})
	return row{"deleted": count}, err
}

func guardianProject(tx *sql.Tx, requested int64) (int64, error) {
	if requested > 0 {
		var ok bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM projects WHERE id=? AND source_type='network')`, requested).Scan(&ok); err != nil {
			return 0, err
		}
		if !ok {
			return 0, invalid("请选择有效的内网")
		}
		return requested, nil
	}
	var id int64
	if err := tx.QueryRow(`SELECT id FROM projects WHERE source_type='network' ORDER BY id LIMIT 1`).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, invalid("请先创建内网")
		}
		return 0, err
	}
	return id, nil
}

func (a *App) guardianSave(kind, table string, id, requestedProject int64, raw json.RawMessage) (any, error) {
	err := transaction(a.db, func(tx *sql.Tx) error {
		projectID := int64(0)
		switch kind {
		case "assets", "risks", "endpoints", "alerts", "memory", "forum_topics", "forum_posts":
			var err error
			projectID, err = guardianProject(tx, requestedProject)
			if err != nil {
				return err
			}
		}
		switch kind {
		case "assets":
			var v gAsset
			if err := decodeGuardianData(raw, &v); err != nil {
				return err
			}
			v.Name = strings.TrimSpace(v.Name)
			mac, ok := normalizeMAC(v.MAC)
			if !ok {
				return invalid("MAC 地址格式无效，应形如 AA:BB:CC:DD:EE:FF")
			}
			if mac != "" {
				ownerTable, ownerID, err := guardianMACOwner(tx, projectID, mac, "guardian_assets", id)
				if err != nil {
					return err
				}
				if ownerTable != "" {
					return invalid("MAC 地址已绑定到另一条资产/终端记录，不能重复使用")
				}
				_ = ownerID
			}
			if !text(v.Name, 240) || len(v.Endpoint) > 240 || len(v.Service) > 240 || len(v.Version) > 240 || len(v.Owner) > 240 || len(v.OS) > 240 || len(v.MAC) > 64 || len(v.Ports) > 2000 || len(v.ServiceList) > 8000 || len(v.Notes) > 8000 {
				return invalid("资产字段无效或过长")
			}
			if id > 0 {
				return changed(tx.Exec(`UPDATE guardian_assets SET project_id=?,name=?,endpoint=?,service=?,version=?,owner=?,notes=?,os=?,mac=?,ports=?,service_list=?,acknowledged=?,updated=unixepoch() WHERE id=? AND project_id=?`,
					projectID, v.Name, strings.TrimSpace(v.Endpoint), strings.TrimSpace(v.Service), strings.TrimSpace(v.Version), strings.TrimSpace(v.Owner), strings.TrimSpace(v.Notes), strings.TrimSpace(v.OS), mac, strings.TrimSpace(v.Ports), strings.TrimSpace(v.ServiceList), gbool(v.Acknowledged), id, projectID))
			}
			return tx.QueryRow(`INSERT INTO guardian_assets(id,project_id,name,endpoint,service,version,owner,notes,os,mac,ports,service_list,acknowledged) VALUES(`+nextRecordID("guardian_assets")+`,?,?,?,?,?,?,?,?,?,?,?,?) RETURNING id`,
				projectID, v.Name, strings.TrimSpace(v.Endpoint), strings.TrimSpace(v.Service), strings.TrimSpace(v.Version), strings.TrimSpace(v.Owner), strings.TrimSpace(v.Notes), strings.TrimSpace(v.OS), mac, strings.TrimSpace(v.Ports), strings.TrimSpace(v.ServiceList), gbool(v.Acknowledged)).Scan(&id)
		case "risks":
			var v gRisk
			if err := decodeGuardianData(raw, &v); err != nil {
				return err
			}
			v.Title, v.Asset, v.Severity, v.Status = strings.TrimSpace(v.Title), strings.TrimSpace(v.Asset), strings.ToLower(strings.TrimSpace(v.Severity)), strings.ToLower(strings.TrimSpace(v.Status))
			if v.Status == "" {
				v.Status = "open"
			}
			if !text(v.Asset, 240) || (v.Severity != "critical" && v.Severity != "high" && v.Severity != "medium" && v.Severity != "low") || (v.Status != "open" && v.Status != "fixed" && v.Status != "dismissed" && v.Status != "accepted") || len(v.Advisory) > 500 || len(v.Evidence) > 8000 {
				return invalid("风险记录字段无效")
			}
			if id > 0 {
				return changed(tx.Exec(`UPDATE guardian_risks SET project_id=?,title=?,asset=?,severity=?,advisory=?,evidence=?,status=?,updated=unixepoch() WHERE id=? AND project_id=?`,
					projectID, v.Title, v.Asset, v.Severity, strings.TrimSpace(v.Advisory), strings.TrimSpace(v.Evidence), v.Status, id, projectID))
			}
			return tx.QueryRow(`INSERT INTO guardian_risks(id,project_id,title,asset,severity,advisory,evidence,status) VALUES(`+nextRecordID("guardian_risks")+`,?,?,?,?,?,?,?) RETURNING id`,
				projectID, v.Title, v.Asset, v.Severity, strings.TrimSpace(v.Advisory), strings.TrimSpace(v.Evidence), v.Status).Scan(&id)
		case "endpoints":
			var v gEndpoint
			if err := decodeGuardianData(raw, &v); err != nil {
				return err
			}
			v.Name = strings.TrimSpace(v.Name)
			mac, ok := normalizeMAC(v.MAC)
			if !ok {
				return invalid("MAC 地址格式无效，应形如 AA:BB:CC:DD:EE:FF")
			}
			if id <= 0 {
				return invalid("终端发现由 Agent 自动登记，不支持手动新建")
			}
			var exists int
			if err := tx.QueryRow(`SELECT 1 FROM guardian_endpoints WHERE id=? AND project_id=?`, id, projectID).Scan(&exists); err != nil {
				return invalid("终端记录不存在或不属于当前内网")
			}
			if mac != "" {
				ownerTable, ownerID, err := guardianMACOwner(tx, projectID, mac, "guardian_endpoints", id)
				if err != nil {
					return err
				}
				if ownerTable != "" {
					return invalid("MAC 地址已绑定到另一条资产/终端记录，不能重复使用")
				}
				_ = ownerID
			}
			if !text(v.Name, 240) || len(v.Address) > 240 || len(v.OS) > 240 || len(v.Version) > 240 || len(v.Ports) > 2000 || len(v.Services) > 8000 || len(v.Notes) > 8000 {
				return invalid("终端字段无效或过长")
			}
			return changed(tx.Exec(`UPDATE guardian_endpoints SET name=?,address=?,os=?,version=?,ports=?,mac=?,services=?,acknowledged=?,notes=?,updated=unixepoch() WHERE id=? AND project_id=?`,
				v.Name, strings.TrimSpace(v.Address), strings.TrimSpace(v.OS), strings.TrimSpace(v.Version), strings.TrimSpace(v.Ports), mac, strings.TrimSpace(v.Services), gbool(v.Acknowledged), strings.TrimSpace(v.Notes), id, projectID))
		case "tools":
			var v gTool
			if err := decodeGuardianData(raw, &v); err != nil {
				return err
			}
			v.Name, v.Version, v.State = strings.TrimSpace(v.Name), strings.TrimSpace(v.Version), strings.ToLower(strings.TrimSpace(v.State))
			if v.State == "" {
				v.State = "active"
			}
			if v.Version == "" {
				v.Version = "1"
			}
			if !text(v.Name, 240) || len(v.Description) > 4000 || len(v.Params) > 4000 || len(v.Version) > 80 || (v.State != "active" && v.State != "disabled") {
				return invalid("工具字段无效")
			}
			if id > 0 {
				return changed(tx.Exec(`UPDATE guardian_tools SET name=?,description=?,params=?,version=?,state=?,updated=unixepoch() WHERE id=?`,
					v.Name, strings.TrimSpace(v.Description), strings.TrimSpace(v.Params), v.Version, v.State, id))
			}
			return tx.QueryRow(`INSERT INTO guardian_tools(id,name,description,params,version,state) VALUES(`+nextRecordID("guardian_tools")+`,?,?,?,?,?) RETURNING id`,
				v.Name, strings.TrimSpace(v.Description), strings.TrimSpace(v.Params), v.Version, v.State).Scan(&id)
		case "tasks":
			var v gTask
			if err := decodeGuardianData(raw, &v); err != nil {
				return err
			}
			v.Name, v.Kind, v.State = strings.TrimSpace(v.Name), strings.ToLower(strings.TrimSpace(v.Kind)), strings.ToLower(strings.TrimSpace(v.State))
			if v.Kind == "" {
				v.Kind = "scheduled"
			}
			if v.State == "" {
				v.State = "active"
			}
			if !text(v.Name, 240) || (v.Kind != "scheduled" && v.Kind != "continuous") || (v.State != "active" && v.State != "paused") || len(v.Scope) > 4000 || len(v.Notes) > 4000 || v.IntervalMinutes < 0 || v.IntervalMinutes > 43200 {
				return invalid("评估任务字段无效")
			}
			if id > 0 {
				return changed(tx.Exec(`UPDATE guardian_tasks SET name=?,kind=?,scope=?,interval_minutes=?,state=?,notes=?,
 next_run=CASE WHEN ?='active' AND ?>0 THEN unixepoch()+?*60 ELSE NULL END,updated=unixepoch() WHERE id=?`,
					v.Name, v.Kind, strings.TrimSpace(v.Scope), v.IntervalMinutes, v.State, strings.TrimSpace(v.Notes), v.State, v.IntervalMinutes, v.IntervalMinutes, id))
			}
			return tx.QueryRow(`INSERT INTO guardian_tasks(id,name,kind,scope,interval_minutes,state,notes,next_run) VALUES(`+nextRecordID("guardian_tasks")+`,?,?,?,?,?,?,CASE WHEN ?='active' AND ?>0 THEN unixepoch()+?*60 ELSE NULL END) RETURNING id`,
				v.Name, v.Kind, strings.TrimSpace(v.Scope), v.IntervalMinutes, v.State, strings.TrimSpace(v.Notes), v.State, v.IntervalMinutes, v.IntervalMinutes).Scan(&id)
		case "alerts":
			var v gAlert
			if err := decodeGuardianData(raw, &v); err != nil {
				return err
			}
			v.Kind, v.Asset, v.Target, v.Message = strings.TrimSpace(v.Kind), strings.TrimSpace(v.Asset), strings.TrimSpace(v.Target), strings.TrimSpace(v.Message)
			if v.Kind == "" {
				v.Kind = "risk"
			}
			if !text(v.Kind, 80) || len(v.Asset) > 240 || len(v.Target) > 240 || !text(v.Message, 2000) {
				return invalid("告警字段无效")
			}
			if id > 0 {
				return changed(tx.Exec(`UPDATE guardian_alerts SET project_id=?,kind=?,asset=?,target=?,message=?,acknowledged=? WHERE id=? AND project_id=?`,
					projectID, v.Kind, v.Asset, v.Target, v.Message, gbool(v.Acknowledged), id, projectID))
			}
			return tx.QueryRow(`INSERT INTO guardian_alerts(id,project_id,kind,asset,target,message,acknowledged) VALUES(`+nextRecordID("guardian_alerts")+`,?,?,?,?,?,?) RETURNING id`,
				projectID, v.Kind, v.Asset, v.Target, v.Message, gbool(v.Acknowledged)).Scan(&id)
		case "memory":
			var v gMemory
			if err := decodeGuardianData(raw, &v); err != nil {
				return err
			}
			v.Title, v.Source = strings.TrimSpace(v.Title), strings.TrimSpace(v.Source)
			if v.Source == "" {
				v.Source = "手动"
			}
			if !text(v.Title, 240) || !text(v.Body, 16000) || len(v.Source) > 120 {
				return invalid("评估记忆字段无效")
			}
			if id > 0 {
				return changed(tx.Exec(`UPDATE guardian_memory SET project_id=?,title=?,body=?,source=?,updated=unixepoch() WHERE id=? AND project_id=?`, projectID, v.Title, strings.TrimSpace(v.Body), v.Source, id, projectID))
			}
			return tx.QueryRow(`INSERT INTO guardian_memory(id,project_id,title,body,source) VALUES(`+nextRecordID("guardian_memory")+`,?,?,?,?) RETURNING id`,
				projectID, v.Title, strings.TrimSpace(v.Body), v.Source).Scan(&id)
		case "forum_topics":
			var v gTopic
			if err := decodeGuardianData(raw, &v); err != nil {
				return err
			}
			v.Title, v.Author = strings.TrimSpace(v.Title), strings.TrimSpace(v.Author)
			if v.Author == "" {
				v.Author = "我"
			}
			if !text(v.Title, 240) || len(v.Body) > 16000 || len(v.Author) > 120 {
				return invalid("主题字段无效")
			}
			if id > 0 {
				return changed(tx.Exec(`UPDATE guardian_forum_topics SET project_id=?,title=?,body=?,author=?,pinned=?,locked=?,updated=unixepoch() WHERE id=? AND project_id=?`,
					projectID, v.Title, strings.TrimSpace(v.Body), v.Author, gbool(v.Pinned), gbool(v.Locked), id, projectID))
			}
			topicID, err := nextGuardianForumID(tx)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO guardian_forum_topics(id,project_id,title,body,author,pinned,locked) VALUES(?,?,?,?,?,?,?)`,
				topicID, projectID, v.Title, strings.TrimSpace(v.Body), v.Author, gbool(v.Pinned), gbool(v.Locked)); err != nil {
				return err
			}
			id = topicID
			return nil
		case "forum_posts":
			var v gPost
			if err := decodeGuardianData(raw, &v); err != nil {
				return err
			}
			v.Author = strings.TrimSpace(v.Author)
			if v.Author == "" {
				v.Author = "我"
			}
			if v.TopicID <= 0 || !text(v.Body, 16000) || len(v.Author) > 120 {
				return invalid("回复字段无效")
			}
			var exists bool
			if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM guardian_forum_topics WHERE id=? AND project_id=?)`, v.TopicID, projectID).Scan(&exists); err != nil || !exists {
				return invalid("主题不存在或不属于当前内网")
			}
			if id > 0 {
				var oldProject int64
				if err := tx.QueryRow(`SELECT t.project_id FROM guardian_forum_posts p JOIN guardian_forum_topics t ON t.id=p.topic_id WHERE p.id=?`, id).Scan(&oldProject); err != nil || oldProject != projectID {
					return invalid("回复不存在或不属于当前内网")
				}
				if err := changed(tx.Exec(`UPDATE guardian_forum_posts SET topic_id=?,author=?,body=? WHERE id=?`, v.TopicID, v.Author, strings.TrimSpace(v.Body), id)); err != nil {
					return err
				}
			} else {
				postID, err := nextGuardianForumID(tx)
				if err != nil {
					return err
				}
				if _, err := tx.Exec(`INSERT INTO guardian_forum_posts(id,topic_id,author,body) VALUES(?,?,?,?)`,
					postID, v.TopicID, v.Author, strings.TrimSpace(v.Body)); err != nil {
					return err
				}
				id = postID
			}
			_, err := tx.Exec(`UPDATE guardian_forum_topics SET updated=unixepoch() WHERE id=?`, v.TopicID)
			return err
		}
		return invalid("不支持的内网评估类型")
	})
	if err != nil {
		return nil, err
	}
	return row{"ok": true, "id": id}, nil
}
