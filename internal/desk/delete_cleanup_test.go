package desk

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDeleteCleansOrphanSessionFilesAndFindingAuthor(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	if _, err := a.db.Exec(`INSERT INTO models(id,name,endpoint,model,protocol,effort,stream,key_env) VALUES(1,'demo','http://localhost','demo','responses','high',0,'');
INSERT INTO projects(id,name,source,branch) VALUES(1,'one','a','main'),(2,'two','b','main');
INSERT INTO tasks(id,project_id,model_id,module,kind,sha,origin,prompt_id,agents,minutes,tokens,state) VALUES(1,1,1,'review','snapshot','','manual',(SELECT max(id) FROM prompts),1,1,50000,'paused'),(2,2,1,'review','snapshot','','manual',(SELECT max(id) FROM prompts),1,1,50000,'paused');
INSERT INTO findings(project_id,title,severity,path,line,evidence,recommendation,impact,cwe,state,author_task,author_member) VALUES(1,'p1','high','a.go',1,'e','r','i','CWE-1','open',1,'Agent'),(2,'p2','low','b.go',1,'e','r','i','CWE-1','open',2,'Agent');`); err != nil {
		t.Fatal(err)
	}
	// Session files exist even though metadata was cleared.
	paths := []string{filepath.Join(a.sessionDir, sessionName(1)), filepath.Join(a.sessionDir, historyName(1))}
	for _, p := range paths {
		if err := os.WriteFile(p, []byte("{}\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	request(t, a, "tasks/delete", row{"ids": []int{1}, "confirm": true}, 200)
	for _, p := range paths {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("orphan session file left behind: %s %v", p, err)
		}
	}
	var authorTask any
	var authorMember string
	if err := a.db.QueryRow(`SELECT author_task,author_member FROM findings WHERE title='p1'`).Scan(&authorTask, &authorMember); err != nil || authorTask != nil || authorMember != "" {
		t.Fatalf("finding author reference not cleared: %v %q %v", authorTask, authorMember, err)
	}
	request(t, a, "projects/delete", row{"ids": []int{1}, "confirm": true}, 200)
	var count int
	if err := a.db.QueryRow(`SELECT count(*) FROM findings WHERE project_id=1`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("project findings left behind: %d %v", count, err)
	}
	if err := a.db.QueryRow(`SELECT count(*) FROM findings WHERE project_id=2`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("other project findings removed: %d %v", count, err)
	}
}
