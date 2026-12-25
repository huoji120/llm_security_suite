package desk

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type gNetwork struct {
	Name, Scope             string
	ClientID                int64 `json:"client_id"`
	ModelID                 int64 `json:"model_id"`
	Agents, Minutes, Tokens int
	Calls                   *int `json:"calls"`
}

func (a *App) guardianNetwork(req guardianRequest) (any, error) {
	switch req.Action {
	case "save", "":
		var v gNetwork
		if err := decodeGuardianData(req.Data, &v); err != nil {
			return nil, err
		}
		v.Name, v.Scope = strings.TrimSpace(v.Name), strings.TrimSpace(v.Scope)
		calls := 10000
		if v.Calls != nil {
			calls = *v.Calls
		}
		if !text(v.Name, 240) || !text(v.Scope, 4000) || v.Agents < 1 || v.Agents > 12 || v.Minutes < 0 || v.Minutes > 1440 || v.Tokens < 0 || v.Tokens > 1000000000 || calls < 0 || calls > 1000000000 {
			return nil, invalid("请填写内网名称、授权范围、Agent 人数和预算")
		}
		var enabled, remote, conversation, online int
		if err := a.db.QueryRow(`SELECT enabled,remote_api,conversation_api,last_seen>=unixepoch()-30 FROM clients WHERE id=?`, v.ClientID).Scan(&enabled, &remote, &conversation, &online); err != nil || enabled == 0 || remote == 0 || conversation == 0 || online == 0 {
			return nil, invalid("请选择在线且支持远程工具的客户端")
		}
		var keyEnv string
		var hasKey int
		if err := a.db.QueryRow(`SELECT key_env,api_key!='' FROM models WHERE id=?`, v.ModelID).Scan(&keyEnv, &hasKey); err != nil || hasKey == 0 && os.Getenv(keyEnv) == "" {
			return nil, invalid("请选择已配置密钥的模型")
		}
		modelsBytes, _ := json.Marshal([]int64{v.ModelID})
		models := string(modelsBytes)
		var id int64
		if req.ID > 0 {
			if err := changed(a.db.Exec(`UPDATE projects SET name=?,source=?,branch='',source_type='network',directory=0,client_id=?,model_id=?,agents=?,agent_models=?,minutes=?,tokens=?,calls_limit=?,interval=0,next_poll=0,cursor='',sync_error='' WHERE id=? AND source_type='network'`,
				v.Name, v.Scope, v.ClientID, v.ModelID, v.Agents, models, v.Minutes, v.Tokens, calls, req.ID)); err != nil {
				return nil, err
			}
			return row{"ok": true, "id": req.ID}, nil
		}
		err := a.db.QueryRow(`INSERT INTO projects(id,name,source,branch,source_type,directory,client_id,model_id,agents,agent_models,minutes,tokens,calls_limit,interval,next_poll,cursor,sync_error)
 VALUES(`+nextRecordID("projects")+`,?,?,'','network',0,?,?,?,?,?,?,?,0,0,'','') RETURNING id`,
			v.Name, v.Scope, v.ClientID, v.ModelID, v.Agents, models, v.Minutes, v.Tokens, calls).Scan(&id)
		return row{"ok": true, "id": id}, err
	case "delete":
		if req.ID <= 0 {
			return nil, invalid("内网编号无效")
		}
		if err := a.guardianDeleteNetwork(req.ID); err != nil {
			return nil, err
		}
		return row{"deleted": 1}, nil
	case "scan":
		if req.ID <= 0 {
			return nil, invalid("内网编号无效")
		}
		var prompt struct {
			Prompt string `json:"prompt"`
		}
		if len(req.Data) > 0 {
			if err := decodeGuardianData(req.Data, &prompt); err != nil {
				return nil, err
			}
		}
		prompt.Prompt = strings.TrimSpace(prompt.Prompt)
		if !text(prompt.Prompt, 65536) && prompt.Prompt != "" {
			return nil, invalid("任务提示词过长")
		}
		var name, scope, agentModels string
		var clientID, modelID int64
		var agents, minutes, tokens, calls int
		var infinite bool
		if err := a.db.QueryRow(`SELECT p.name,p.source,p.client_id,p.model_id,p.agents,p.agent_models,p.minutes,p.tokens,p.calls_limit,p.infinite FROM projects p WHERE p.id=? AND p.source_type='network'`, req.ID).Scan(&name, &scope, &clientID, &modelID, &agents, &agentModels, &minutes, &tokens, &calls, &infinite); err != nil {
			return nil, invalid("内网不存在")
		}
		var enabled, remote, conversation, online int
		if err := a.db.QueryRow(`SELECT enabled,remote_api,conversation_api,last_seen>=unixepoch()-30 FROM clients WHERE id=?`, clientID).Scan(&enabled, &remote, &conversation, &online); err != nil || enabled == 0 || remote == 0 || conversation == 0 || online == 0 {
			return nil, invalid("请选择在线且支持远程工具的客户端")
		}
		var keyEnv string
		var hasKey int
		if err := a.db.QueryRow(`SELECT key_env,api_key!='' FROM models WHERE id=?`, modelID).Scan(&keyEnv, &hasKey); err != nil || hasKey == 0 && os.Getenv(keyEnv) == "" {
			return nil, invalid("请先配置模型密钥")
		}
		var tid int64
		err := a.db.QueryRow(`INSERT INTO tasks(id,project_id,model_id,module,kind,sha,origin,agents,agent_models,minutes,tokens,calls_limit,client_id,source_type,prompt_id,prompt_text,state,infinite)
 VALUES(`+nextRecordID("tasks")+`,?,?, 'guardian','network','','manual',?,?,?,?,?,?, 'network',(SELECT max(id) FROM prompts WHERE scope='guardian'),?,'queued',?) RETURNING id`,
			req.ID, modelID, agents, agentModels, minutes, tokens, calls, clientID, prompt.Prompt, infinite).Scan(&tid)
		if err != nil {
			return nil, err
		}
		return row{"ok": true, "task_id": tid, "network": name, "scope": scope}, nil
	}
	return nil, invalid("不支持的内网操作")
}

func (a *App) guardianDeleteNetwork(pid int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, run := range a.runs {
		if run.assignment.Project == pid && run.assignment.Source.Type == "network" {
			return invalid("该内网存在运行中的扫描任务，请先停止")
		}
	}
	return a.withSessionRemoval(func(tx *sql.Tx, stage func(string) error) error {
		var exists int
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM projects WHERE id=? AND source_type='network')`, pid).Scan(&exists); err != nil || exists == 0 {
			return invalid("内网不存在")
		}
		var busy int
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE project_id=? AND state IN ('running','queued'))`, pid).Scan(&busy); err != nil {
			return err
		}
		if busy != 0 {
			return invalid("该内网存在运行或排队中的扫描任务，请先停止")
		}
		rows, err := query(tx, `SELECT id FROM tasks WHERE project_id=?`, pid)
		if err != nil {
			return err
		}
		for _, r := range rows {
			tid := r["id"].(int64)
			for _, file := range []string{filepath.Join(a.sessionDir, sessionName(tid)), filepath.Join(a.sessionDir, historyName(tid))} {
				st, e := os.Lstat(file)
				if errors.Is(e, os.ErrNotExist) {
					continue
				}
				if e != nil || !st.Mode().IsRegular() {
					return invalid("关联会话文件异常")
				}
				if err := stage(file); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(`DELETE FROM guardian_forum_posts WHERE topic_id IN (SELECT id FROM guardian_forum_topics WHERE project_id=?);
 DELETE FROM guardian_forum_topics WHERE project_id=?;
 DELETE FROM guardian_assets WHERE project_id=?;
 DELETE FROM guardian_risks WHERE project_id=?;
 DELETE FROM guardian_endpoints WHERE project_id=?;
 DELETE FROM guardian_alerts WHERE project_id=?;
 DELETE FROM guardian_memory WHERE project_id=?;`, pid, pid, pid, pid, pid, pid, pid); err != nil {
			return err
		}
		_, err = tx.Exec(`DELETE FROM guardian_approvals WHERE task_id IN (SELECT id FROM tasks WHERE project_id=?);
 DELETE FROM forum_inbox WHERE task_id IN (SELECT id FROM tasks WHERE project_id=?);
 UPDATE forum_deletions SET task_id=NULL WHERE task_id IN (SELECT id FROM tasks WHERE project_id=?);
 DELETE FROM recommendations WHERE task_id IN (SELECT id FROM tasks WHERE project_id=?);
 UPDATE knowledge SET source=NULL WHERE source IN (SELECT id FROM tasks WHERE project_id=?);
 DELETE FROM remote_actions WHERE task_id IN (SELECT id FROM tasks WHERE project_id=?);
 DELETE FROM calls WHERE task_id IN (SELECT id FROM tasks WHERE project_id=?);
 DELETE FROM agent_messages WHERE task_id IN (SELECT id FROM tasks WHERE project_id=?);
 DELETE FROM agent_turns WHERE task_id IN (SELECT id FROM tasks WHERE project_id=?);
 DELETE FROM members WHERE task_id IN (SELECT id FROM tasks WHERE project_id=?);
 DELETE FROM tasks WHERE project_id=?;
 DELETE FROM projects WHERE id=? AND source_type='network';`, pid, pid, pid, pid, pid, pid, pid, pid, pid, pid, pid, pid)
		return err
	})
}

func (a *App) guardianDecision(req guardianRequest) (any, error) {
	if req.ID <= 0 || (req.Action != "approve" && req.Action != "reject") {
		return nil, invalid("审批操作无效")
	}
	var v struct {
		Reason string `json:"reason"`
	}
	if len(req.Data) > 0 {
		if err := decodeGuardianData(req.Data, &v); err != nil {
			return nil, err
		}
	}
	v.Reason = strings.TrimSpace(v.Reason)
	if req.Action == "reject" && !text(v.Reason, 1000) {
		return nil, invalid("拒绝审批需要填写原因")
	}
	if len(v.Reason) > 1000 {
		return nil, invalid("审批说明过长")
	}
	status := "approved"
	if req.Action == "reject" {
		status = "rejected"
	}
	var taskID int64
	var target, finding, plan string
	err := transaction(a.db, func(tx *sql.Tx) error {
		var state, member, callID, risk string
		err := tx.QueryRow(`SELECT task_id,member,call_id,target,finding,plan,risk,status FROM guardian_approvals
 WHERE id=? AND (?=0 OR task_id IN (SELECT id FROM tasks WHERE project_id=? AND module='guardian'))`, req.ID, req.ProjectID, req.ProjectID).Scan(&taskID, &member, &callID, &target, &finding, &plan, &risk, &state)
		if errors.Is(err, sql.ErrNoRows) {
			return invalid("审批记录不存在")
		}
		if err != nil {
			return err
		}
		if state != "pending" {
			return invalid("该审批已处理")
		}
		if err := changed(tx.Exec(`UPDATE guardian_approvals SET status=?,decision=?,decided=unixepoch() WHERE id=? AND status='pending'`, status, v.Reason, req.ID)); err != nil {
			return err
		}
		body := ""
		if status == "approved" {
			body = "人审核通过，可以执行（审批 #" + jsonInt(req.ID) + "）。目标：" + target + "；允许动作：" + plan
		} else {
			body = "人审核拒绝（审批 #" + jsonInt(req.ID) + "）：" + v.Reason + "。不要执行该操作。"
		}
		_, err = tx.Exec(`INSERT INTO agent_messages(task_id,member,body,state) VALUES(?,0,?,'pending')`, taskID, body)
		return err
	})
	if err != nil {
		return nil, err
	}
	return row{"ok": true, "id": req.ID, "status": status, "task_id": taskID, "target": target, "finding": finding, "plan": plan, "reason": v.Reason}, nil
}

func jsonInt(n int64) string {
	return strconv.FormatInt(n, 10)
}
