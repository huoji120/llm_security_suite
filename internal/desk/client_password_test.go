package desk

import (
	"bytes"
	"strings"
	"testing"

	wire "code-review-agent/internal/reviewwire"
)

func TestClientPasswordLifecycle(t *testing.T) {
	dir := t.TempDir()
	a := workspace(t, dir)
	const secret = "test-only-long-password"
	const route = "clients/1/password"
	created := request(t, a, "clients", row{"password": secret}, 200)
	var raw []byte
	if err := a.db.QueryRow(`SELECT saved_password FROM clients WHERE id=1`).Scan(&raw); err != nil || len(raw) == 0 || bytes.Contains(raw, []byte(secret)) {
		t.Fatal("password not protected at rest", err)
	}
	if strings.Contains(encode(created), secret) {
		t.Fatal("password leaked in pairing result")
	}
	a.Close()
	a = workspace(t, dir)
	defer a.Close()
	if request(t, a, route, row{}, 200)["password"] != secret {
		t.Fatal("cannot reveal after restart")
	}
	list, err := a.clients(nil)
	if err != nil || strings.Contains(encode(list), secret) || strings.Contains(encode(list), "saved_password") {
		t.Fatal("client list leaked credential", err)
	}
	if _, err := a.db.Exec(`UPDATE clients SET saved_password=NULL,last_seen=unixepoch() WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	request(t, a, route, row{}, 400)
	request(t, a, route, row{"password": "not-the-original"}, 400)
	request(t, a, route, row{"password": secret}, 200)
	if request(t, a, route, row{}, 200)["password"] != secret {
		t.Fatal("cannot reveal after enrollment")
	}
	var online bool
	if err := a.db.QueryRow(`SELECT last_seen>0 AND password_hash=? FROM clients WHERE id=1`, wire.Tag(wire.Key(secret, a.workerSalt))).Scan(&online); err != nil || !online {
		t.Fatal("enrollment disturbed pairing")
	}
	request(t, a, "clients/1", row{"action": "pair", "password": "new-test-password"}, 200)
	if request(t, a, route, row{}, 200)["password"] != "new-test-password" {
		t.Fatal("password did not rotate")
	}
	request(t, a, "clients/1", row{"action": "kick"}, 200)
	request(t, a, route, row{}, 400)
	if err := a.db.QueryRow(`SELECT saved_password FROM clients WHERE id=1`).Scan(&raw); err != nil || len(raw) != 0 {
		t.Fatal("revoked credential retained")
	}
}
func TestOfflineDoesNotCancelQueuedTasks(t *testing.T) {
	a := workspace(t, t.TempDir())
	defer a.Close()
	activeTeam(t, a)
	request(t, a, "clients", row{"password": "offline-password"}, 200)
	if _, err := a.db.Exec(`UPDATE tasks SET state='queued',client_id=1 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	_, err := a.recordLocked(1, wire.Submission{Event: "offline"})
	a.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	var state string
	if err = a.db.QueryRow(`SELECT state FROM tasks WHERE id=1`).Scan(&state); err != nil || state != "queued" {
		t.Fatal("temporary disconnection cleared queue", err, state)
	}
}
