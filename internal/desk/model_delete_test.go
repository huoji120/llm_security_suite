package desk

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	wire "code-review-agent/internal/reviewwire"
)

func wireSource(name, typ, branch string) wire.Source {
	return wire.Source{Name: name, Type: typ, Branch: branch}
}

func TestDeleteModel(t *testing.T) {
	a := workspace(t, t.TempDir()+"/data")
	defer a.Close()
	if _, err := a.db.Exec(`INSERT INTO models(id,name,endpoint,model,protocol,effort,stream,key_env,api_key) VALUES
 (1,'unused','http://localhost','demo','responses','high',1,'','saved'),
 (2,'dreamonly','http://localhost','demo','responses','high',1,'','saved'),
 (3,'projectonly','http://localhost','demo','responses','high',1,'','saved'),
 (4,'taskused','http://localhost','demo','responses','high',1,'','saved')`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec(`INSERT INTO projects(id,name,source,branch,source_type,client_id,model_id) VALUES(1,'p','demo','main','local',NULL,3)`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec(`INSERT INTO tasks(id,project_id,model_id,module,kind,sha,origin,prompt_id,agents,minutes,tokens) VALUES(1,1,4,'review','snapshot','','manual',1,1,1,100)`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec(`UPDATE dream_config SET model_id=2 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec(`INSERT INTO inline_support(model_id) VALUES(2)`); err != nil {
		t.Fatal(err)
	}
	// Unconfirmed requests are rejected.
	request(t, a, "models/delete", row{"id": 1}, 400)
	// A model referenced by any task cannot be removed.
	request(t, a, "models/delete", row{"id": 4, "confirm": true}, 400)
	var count int
	a.db.QueryRow(`SELECT count(*) FROM models WHERE id=4`).Scan(&count)
	if count != 1 {
		t.Fatal("task-referenced model was deleted")
	}
	// A project-only binding is cleared and the model removed.
	request(t, a, "models/delete", row{"id": 3, "confirm": true}, 200)
	a.db.QueryRow(`SELECT count(*) FROM models WHERE id=3`).Scan(&count)
	if count != 0 {
		t.Fatal("project-bound model not deleted")
	}
	var projectModel int
	if err := a.db.QueryRow(`SELECT coalesce(model_id,0) FROM projects WHERE id=1`).Scan(&projectModel); err != nil || projectModel != 0 {
		t.Fatal("project binding not cleared", projectModel, err)
	}
	// Dream bindings detach instead of blocking the delete.
	request(t, a, "models/delete", row{"id": 2, "confirm": true}, 200)
	a.db.QueryRow(`SELECT count(*) FROM models WHERE id=2`).Scan(&count)
	if count != 0 {
		t.Fatal("dream-bound model not deleted")
	}
	var dreamModel int
	a.db.QueryRow(`SELECT coalesce(model_id,0) FROM dream_config WHERE id=1`).Scan(&dreamModel)
	if dreamModel != 0 {
		t.Fatal("dream binding not cleared")
	}
	var inline int
	a.db.QueryRow(`SELECT count(*) FROM inline_support`).Scan(&inline)
	if inline != 0 {
		t.Fatal("inline support rows not removed")
	}
	// The unbound model deletes cleanly.
	request(t, a, "models/delete", row{"id": 1, "confirm": true}, 200)
	// Deleting again is rejected.
	request(t, a, "models/delete", row{"id": 1, "confirm": true}, 400)
}

func TestResumeSwitchModel(t *testing.T) {
	a := workspace(t, t.TempDir()+"/data")
	defer a.Close()
	if _, err := a.db.Exec(`INSERT INTO models(id,name,endpoint,model,protocol,effort,stream,key_env,api_key) VALUES
 (1,'old','http://localhost','old-model','responses','high',1,'','saved'),
 (2,'new','http://localhost','new-model','responses','high',1,'','saved')`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec(`INSERT INTO clients(id,name,pairing_key,password_hash,group_name,note,enabled,last_seen,remote_api,conversation_api,catalog) VALUES(1,'c','','','','',1,strftime('%s','now'),1,1,'[{"name":"demo","type":"local","branch":"main"}]')`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec(`INSERT INTO projects(id,name,source,branch,source_type,client_id,model_id) VALUES(1,'p','demo','main','local',1,1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec(`INSERT INTO tasks(id,project_id,model_id,module,kind,sha,origin,prompt_id,agents,minutes,tokens,state,session_hash,started,client_id) VALUES(1,1,1,'review','snapshot','','manual',1,1,1,100,'paused','hash',strftime('%s','now'),1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := a.db.Exec(`INSERT INTO members(task_id,name,state,model_id) VALUES(1,'主 Agent','paused',1)`); err != nil {
		t.Fatal(err)
	}
	// Write a checkpoint bound to the old model with a matching hash.
	doc := sessionDoc{Version: sessionVersion, RemoteVersion: 1, Task: 1, Project: 1, Client: 1, Source: wireSource("demo", "local", "main"), Model: "old-model", AgentLimit: 2, State: "paused", Window: 500000, Threshold: 400000, TrimThreshold: 350000}
	doc.Members = []memberView{{Name: "主 Agent", Model: "old-model", ModelID: 1, State: "paused"}}
	doc.Boundaries = make([]boundary, 1)
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.sessionDir, sessionName(1)), b, 0644); err != nil {
		t.Fatal(err)
	}
	sum := digestBytes(b)
	if _, err := a.db.Exec(`UPDATE tasks SET session_hash=? WHERE id=1`, sum); err != nil {
		t.Fatal(err)
	}
	request(t, a, "tasks/1/resume", row{"minutes": 0, "tokens": 0, "model": 2}, 200)
	var modelID int64
	var modelName string
	if err := a.db.QueryRow(`SELECT t.model_id,m.model FROM tasks t JOIN models m ON m.id=t.model_id WHERE t.id=1`).Scan(&modelID, &modelName); err != nil {
		t.Fatal(err)
	}
	if modelID != 2 || modelName != "new-model" {
		t.Fatal("task did not switch model", modelID, modelName)
	}
	var memberModelID int64
	if err := a.db.QueryRow(`SELECT model_id FROM members WHERE task_id=1 AND name='主 Agent'`).Scan(&memberModelID); err != nil || memberModelID != 2 {
		t.Fatal("member binding not switched", memberModelID, err)
	}
	checkpoint, err := a.readCheckpoint(1)
	if err != nil {
		t.Fatal("checkpoint hash not refreshed", err)
	}
	if checkpoint.Model != "new-model" || checkpoint.Members[0].ModelID != 2 {
		t.Fatal("checkpoint not rewritten", checkpoint.Model, checkpoint.Members[0].ModelID)
	}
	// Switching to the same model is rejected without side effects.
	request(t, a, "tasks/1/resume", row{"minutes": 0, "tokens": 0, "model": 2}, 400)
	// Switching to a missing model is rejected.
	request(t, a, "tasks/1/resume", row{"minutes": 0, "tokens": 0, "model": 99}, 400)
	var still int64
	a.db.QueryRow(`SELECT model_id FROM tasks WHERE id=1`).Scan(&still)
	if still != 2 {
		t.Fatal("failed switch mutated the task", still)
	}
}
