package desk

import (
	"database/sql"
	"net/http"
)

type contextPolicy struct {
	Trigger        string `json:"trigger"`
	CompactPercent int    `json:"compact_percent"`
	TrimPercent    int    `json:"trim_percent"`
	TrimInterval   int    `json:"trim_interval"`
	First          string `json:"first"`
	Keep           int    `json:"keep_rounds"`
}

func (p contextPolicy) validate() error {
	if p.Trigger != "threshold" && p.Trigger != "overflow" {
		return invalid("压缩触发方式无效")
	}
	if p.First != "server" && p.First != "client" {
		return invalid("压缩顺序无效")
	}
	if p.CompactPercent < 1 || p.CompactPercent > 99 || p.TrimPercent < 0 || p.TrimPercent > 99 {
		return invalid("阈值应在 1–99% 之间，裁剪设为 0 可关闭主动裁剪")
	}
	if p.TrimInterval < 1 || p.TrimInterval > 100 {
		return invalid("裁剪间隔应在 1–100% 之间")
	}
	if p.Keep < 1 || p.Keep > 4 {
		return invalid("必须保留最近 1–4 轮完整对话")
	}
	return nil
}
func percentTokens(window, percent int) int {
	if window <= 0 || percent <= 0 {
		return 0
	}
	return max(1, int(int64(window)*int64(percent)/100))
}
func (p contextPolicy) threshold(window int) int {
	if p.Trigger != "threshold" {
		return 0
	}
	return percentTokens(window, p.CompactPercent)
}

func migrateContextPolicy(tx *sql.Tx) error {
	if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS context_policy(
 id INTEGER PRIMARY KEY CHECK(id=1),trigger_mode TEXT NOT NULL,compact_percent INTEGER NOT NULL,trim_percent INTEGER NOT NULL,trim_interval INTEGER NOT NULL,first_method TEXT NOT NULL,keep_rounds INTEGER NOT NULL);
 INSERT OR IGNORE INTO context_policy VALUES(1,'threshold',80,50,5,'server',1);
 CREATE TABLE IF NOT EXISTS inline_support(model_id INTEGER PRIMARY KEY REFERENCES models ON DELETE CASCADE)`); err != nil {
		return err
	}
	var legacy bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('models') WHERE name='compact_threshold')`).Scan(&legacy); err != nil {
		return err
	}
	if legacy {
		// The old opt-in is a capability hint only; the ratio is now global.
		_, err := tx.Exec(`INSERT OR IGNORE INTO inline_support SELECT id FROM models WHERE compact_threshold>0 AND protocol='responses'; ALTER TABLE models DROP COLUMN compact_threshold`)
		return err
	}
	return nil
}
func (a *App) policy() (contextPolicy, error) {
	var p contextPolicy
	err := a.db.QueryRow(`SELECT trigger_mode,compact_percent,trim_percent,trim_interval,first_method,keep_rounds FROM context_policy WHERE id=1`).Scan(&p.Trigger, &p.CompactPercent, &p.TrimPercent, &p.TrimInterval, &p.First, &p.Keep)
	if err != nil {
		return p, err
	}
	return p, p.validate()
}
func (a *App) contextSettings(r *http.Request) (any, error) {
	if r.Method == http.MethodPost {
		var p contextPolicy
		if err := decode(r, &p); err != nil {
			return nil, err
		}
		if err := p.validate(); err != nil {
			return nil, err
		}
		return p, changed(a.db.Exec(`UPDATE context_policy SET trigger_mode=?,compact_percent=?,trim_percent=?,trim_interval=?,first_method=?,keep_rounds=? WHERE id=1`, p.Trigger, p.CompactPercent, p.TrimPercent, p.TrimInterval, p.First, p.Keep))
	}
	return a.policy()
}
