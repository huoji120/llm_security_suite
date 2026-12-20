package desk

import (
	"encoding/json"
	"testing"
)

func TestTaskAndSessionFindingCounts(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	if _, err := a.db.Exec(`INSERT INTO models(id,name,endpoint,model,protocol,effort,stream,key_env) VALUES(1,'demo','http://localhost','demo','responses','high',0,'');
INSERT INTO projects(id,name,source,branch) VALUES(1,'demo','alias','main');
INSERT INTO tasks(id,project_id,model_id,module,kind,sha,origin,prompt_id,agents,minutes,tokens,state) VALUES(1,1,1,'review','snapshot','','manual',(SELECT max(id) FROM prompts),2,1,50000,'paused'),(2,1,1,'review','snapshot','','manual',(SELECT max(id) FROM prompts),2,1,50000,'paused');
UPDATE tasks SET session_hash='hash' WHERE id IN (1,2);
INSERT INTO findings(project_id,title,severity,path,line,evidence,recommendation,impact,cwe,state,author_task) VALUES
 (1,'h1','high','a.go',1,'e','r','i','CWE-1','open',1),
 (1,'h2','high','a.go',2,'e','r','i','CWE-1','fixed',1),
 (1,'m1','medium','a.go',3,'e','r','i','CWE-2','accepted',1),
 (1,'l1','low','a.go',4,'e','r','i','CWE-3','open',1),
 (1,'dismissed-high','high','a.go',5,'e','r','i','CWE-1','dismissed',1),
 (1,'withdrawn-medium','medium','a.go',6,'e','r','i','CWE-2','withdrawn',1),
 (1,'manual-high','high','a.go',7,'e','r','i','CWE-1','open',NULL),
 (1,'task2-low','low','b.go',1,'e','r','i','CWE-3','open',2);`); err != nil {
		t.Fatal(err)
	}
	state := request(t, a, "state", nil, 200)
	tasks := state["tasks"].([]any)
	byID := map[float64]map[string]any{}
	for _, raw := range tasks {
		r := raw.(map[string]any)
		byID[r["id"].(float64)] = r
	}
	check := func(name string, raw any, want map[string]float64) {
		t.Helper()
		if raw == nil {
			t.Fatalf("%s missing finding_counts", name)
		}
		b, _ := json.Marshal(raw)
		var got map[string]float64
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatalf("%s finding_counts invalid: %v", name, err)
		}
		if len(got) != len(want) {
			t.Fatalf("%s counts = %#v, want %#v", name, got, want)
		}
		for k, v := range want {
			if got[k] != v {
				t.Fatalf("%s counts = %#v, want %#v", name, got, want)
			}
		}
	}
	check("task1", byID[1]["finding_counts"], map[string]float64{"high": 2, "medium": 1, "low": 1})
	check("task2", byID[2]["finding_counts"], map[string]float64{"low": 1})

	rawSessions, err := a.listSessions(nil)
	if err != nil {
		t.Fatal(err)
	}
	sessions := rawSessions.([]row)
	byTask := map[int64]row{}
	for _, r := range sessions {
		if tid, ok := r["task_id"].(int64); ok {
			byTask[tid] = r
		}
	}
	check("session1", byTask[1]["finding_counts"], map[string]float64{"high": 2, "medium": 1, "low": 1})
	check("session2", byTask[2]["finding_counts"], map[string]float64{"low": 1})
}
