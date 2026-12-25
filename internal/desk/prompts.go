package desk

import (
	"database/sql"
	"errors"
	"net/http"
	"os"
	"strings"
)

const defaultGuardianPrompt = `你正在执行授权内网安全评估任务。必须全程使用中文工作，包括评估计划、工具调用说明、资产/终端/漏洞登记、人工审批申请和最终报告。
目标：仅在任务给定的授权范围内发现资产、终端、服务、版本、暴露端口和潜在漏洞，并记录可复核的证据。
严格边界：
1. 只能在授权范围内进行资产发现、端口/服务识别、版本与 banner/HTTP 指纹、公开配置检查和低风险非破坏性验证。
2. 严禁渗透利用漏洞：不得执行 exploit、获取 shell、命令执行利用、写入/上传/删除文件、凭据窃取或爆破、提权、横向移动、持久化、读取或导出敏感数据、拒绝服务或任何破坏性操作。
3. 只报告“可能存在的漏洞”，写清证据、置信度和进一步确认所需条件；不得把推测当作已利用成功。
4. 发现弱口令成功、已登录、疑似可利用、需要进入系统查看内部内容或执行深度验证时，立即停止进一步操作，由主 Agent 调用 request_approval 提交人工审批；收到“人审核通过，可以执行”后只能按批准的目标和动作范围继续。
5. 发现终端/主机时用 report_endpoint 登记名称、地址、操作系统、版本、暴露端口和备注；发现资产/服务用 report_asset 登记；发现疑似漏洞用 report_finding 登记。
6. 普通模式完成评估后主 Agent 可直接输出最终总结并结束任务；无限模式必须持续扫描，直到系统预算耗尽或人工停止。子 Agent 不调用工具直接输出结论即结束自己的子任务。
区分已观察到的事实与需要进一步验证的推断，不得编造资产或漏洞。`

func seedPrompt(db *sql.DB, embedded string) error {
	var exists bool
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM prompts)`).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		raw, err := os.ReadFile("prompts/system.md")
		if err == nil {
			embedded = string(raw)
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if !text(embedded, 65536) {
			return invalid("系统提示词为空或超过 64 KiB")
		}
		if err := transaction(db, func(tx *sql.Tx) error {
			if _, err := tx.Exec(`INSERT INTO prompts(body,origin,scope) VALUES(?,'prompts/system.md','code')`, embedded); err != nil {
				return err
			}
			// The old terminal template requires tools the web module does not expose.
			// Preserve the original for inspection and migrate only compatible preferences.
			if legacy(embedded) {
				var prefs []string
				for _, s := range strings.Split(embedded, "\n") {
					if strings.HasPrefix(s, "必须全程使用中文") || strings.HasPrefix(s, "不要尝试写文件") {
						prefs = append(prefs, strings.TrimSpace(s))
					}
				}
				prefs = append(prefs, "结论按代码位置、潜在功能回归、建议修改和测试用例组织。区分已观察到的事实与需要验证的推断。")
				_, err := tx.Exec(`INSERT INTO prompts(body,origin,scope) VALUES(?,'网页审查 · 迁移版','code')`, strings.Join(prefs, "\n"))
				return err
			}
			return nil
		}); err != nil {
			return err
		}
	} else if _, err := db.Exec(`UPDATE prompts SET scope='code' WHERE scope=''`); err != nil {
		return err
	}
	var guardianExists bool
	if err := db.QueryRow(`SELECT EXISTS(SELECT 1 FROM prompts WHERE scope='guardian')`).Scan(&guardianExists); err != nil {
		return err
	}
	if guardianExists {
		return nil
	}
	body := defaultGuardianPrompt
	raw, err := os.ReadFile("prompts/guardian.md")
	if err == nil {
		body = string(raw)
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !text(body, 65536) {
		return invalid("内网扫描提示词为空或超过 64 KiB")
	}
	_, err = db.Exec(`INSERT INTO prompts(body,origin,scope) VALUES(?,'prompts/guardian.md','guardian')`, body)
	return err
}
func legacy(body string) bool {
	return strings.Contains(body, "`report_finding`") || strings.Contains(body, "`file_review_update`")
}
func (a *App) prompts(_ *http.Request) (any, error) {
	return query(a.db, `SELECT * FROM prompts ORDER BY scope DESC,id DESC`)
}
func (a *App) savePrompt(r *http.Request) (any, error) {
	var v struct {
		Body  string
		Base  int64
		Scope string
	}
	if decode(r, &v) != nil || !text(v.Body, 65536) {
		return nil, invalid("提示词不能为空或超过 64 KiB")
	}
	v.Scope = strings.TrimSpace(v.Scope)
	if v.Scope == "" {
		v.Scope = "code"
	}
	if v.Scope != "code" && v.Scope != "guardian" {
		return nil, invalid("提示词类型必须是代码审计或内网扫描")
	}
	if v.Scope == "code" && legacy(v.Body) {
		return nil, invalid("请删除旧版工具指令，使用网页审查支持的工具")
	}
	return true, changed(a.db.Exec(`INSERT INTO prompts(body,origin,scope) SELECT ?,'网页编辑',? WHERE (SELECT max(id) FROM prompts WHERE scope=?)=?`, v.Body, v.Scope, v.Scope, v.Base))
}
