import { useState } from "react";
import { Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { ScrollArea } from "@/components/ui/scroll-area";
import { api } from "./api";
import { Form, Failure, type Refresh } from "./common";

export function useSelection(
  kind: "tasks" | "projects",
  available: number[],
  refresh: Refresh,
  project = 0,
) {
  const [chosen, choose] = useState(new Set<number>()),
    [error, fail] = useState(""),
    [busy, wait] = useState(false);
  const projects = kind === "projects",
    label = projects ? "项目" : "任务";
  const all = available.length > 0 && available.every((id) => chosen.has(id));
  function toggle(ids: number[], on: boolean) {
    choose((prev) => {
      const next = new Set(prev);
      for (const id of ids) {
        if (on) next.add(id);
        else next.delete(id);
      }
      return next;
    });
  }
  function clear() {
    choose(new Set());
    fail("");
  }
  async function selectAll() {
    if (projects) {
      choose(new Set(available));
      return;
    }
    wait(true);
    fail("");
    try {
      const result = await api<{ ids: number[] }>(
        `tasks/deletable?project=${project}`,
      );
      choose(new Set(result.ids));
      if (!result.ids.length) fail("没有可删除的任务");
    } catch (e) {
      fail(String(e));
    } finally {
      wait(false);
    }
  }
  return {
    chosen,
    header: (
      <Checkbox
        aria-label={projects ? "全选可删除项目" : "全选本页可删除任务"}
        checked={
          all ||
          (available.some((id) => chosen.has(id)) ? "indeterminate" : false)
        }
        disabled={busy || !available.length}
        onCheckedChange={(v) => toggle(available, v === true)}
      />
    ),
    checkbox: (id: number, locked: boolean) => (
      <Checkbox
        aria-label={`选择${label} #${id}`}
        disabled={locked || busy}
        checked={chosen.has(id)}
        onCheckedChange={(v) => toggle([id], v === true)}
      />
    ),
    actions: (
      <>
        <Button
          size="sm"
          variant="outline"
          disabled={busy || (projects && !available.length)}
          onClick={selectAll}
        >
          {projects ? "全选项目" : "全选全部页"}
        </Button>
        {chosen.size > 0 && (
          <>
            <Button size="sm" variant="ghost" disabled={busy} onClick={clear}>
              取消选择
            </Button>
            <Form
              title={`永久删除 ${chosen.size} 个${label}？`}
              submit="确认永久删除"
              description={
                (projects
                  ? "将删除所选项目、自动扫描与 CI 配置、全部所属任务、会话、报告、项目论坛和漏洞记录。"
                  : "将删除所选任务、会话、对话、工具记录、报告、关联论坛主题及其全部回复，以及在其他主题下的回复。") +
                "保留客户端源码、模型、全局记忆和技能。此操作不可撤销。"
              }
              trigger={
                <Button disabled={busy} size="sm" variant="destructive">
                  <Trash2 />
                  删除所选 ({chosen.size})
                </Button>
              }
              onSave={async () => {
                await api(`${kind}/delete`, {
                  confirm: true,
                  ids: Array.from(chosen),
                });
                clear();
                refresh();
              }}
            >
              <ScrollArea className="max-h-44 [&_[data-slot=scroll-area-viewport]]:max-h-44">
                <p className="text-sm text-muted-foreground wrap-anywhere">
                  {label}编号：{Array.from(chosen, (id) => `#${id}`).join("、")}
                </p>
              </ScrollArea>
            </Form>
          </>
        )}
      </>
    ),
    error: error && <Failure>{error}</Failure>,
  };
}
