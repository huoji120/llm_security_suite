import { useEffect, useState } from "react";
import { Folder, FileText, History, Moon, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { CardDescription } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { MemoryExplorer } from "./memory-explorer";
import {
  Item,
  ItemContent,
  ItemTitle,
  ItemDescription,
  ItemActions,
  ItemMedia,
} from "@/components/ui/item";
import { Tabs, TabsList, TabsTrigger, TabsContent } from "@/components/ui/tabs";
import { api, time, type Model } from "./api";
import {
  Action,
  Choice,
  Empty,
  Failure,
  Field,
  Form,
  Loading,
  Panel,
  useData,
  type Refresh,
} from "./common";
import { Library } from "./workspace";

type Live = { refresh: Refresh; revision: number };
type Entry = {
  id: number;
  path: string;
  hash?: string;
  folder?: boolean;
  created: number;
  action: string;
  actor: string;
};
type Listing = { items: Entry[]; more: boolean };
type Run = {
  id: number;
  model: string;
  reason: string;
  status: string;
  steps: number;
  started: number;
  summary: string;
  actions: { action: string; target: string; ok: number }[];
};
type DreamState = { model_id: number; runs: Run[] };
const statuses: Record<string, string> = {
  completed: "已完成",
  running: "整理中",
  failed: "失败",
  interrupted: "中断",
  stopped: "已停止",
};
const operations: Record<string, string> = {
  replace: "改写",
  move: "移动",
  delete: "删除",
  archive: "归档",
  merge: "合并",
  read: "读取",
  find: "查路径",
  grep: "查正文",
  list: "列目录",
  mkdir: "新建目录",
};
function Dream({ models, revision, refresh }: { models: Model[] } & Live) {
  const { data, error } = useData<DreamState>("dream/settings", revision, 5000);
  const [message, report] = useState("");
  if (!data) return <Loading error={error} />;
  const selected = models.find((m) => m.id === data.model_id),
    latest = data.runs[0];
  return (
    <Panel
      title="Dream 记忆整理"
      action={
        <div className="flex flex-wrap gap-2">
          <Form
            title="配置整理模型"
            description="保存后自动整理，新增记忆后再次调度，每天本地午夜巡检。模型将读取已启用的工作记忆并可能产生费用。"
            trigger={
              <Button variant="outline" size="sm">
                <Moon />
                配置模型
              </Button>
            }
            onSave={async (d) => {
              await api("dream/settings", {
                model_id: Number(d.get("model_id")),
              });
              report("");
              refresh();
            }}
          >
            <Field label="整理模型">
              <Choice
                name="model_id"
                label="整理模型"
                defaultValue={String(data.model_id)}
                options={[
                  ["0", "关闭模型整理，使用本地去重"],
                  ...models.map(
                    (m) =>
                      [
                        String(m.id),
                        `${m.name} · ${m.model}`,
                        !m.ready,
                      ] as const,
                  ),
                ]}
              />
            </Field>
          </Form>
          <Action
            run={async () => {
              const result = await api<{
                queued?: boolean;
                groups: number;
                merged: number;
              }>("dream", {});
              report(
                result.queued
                  ? "已请求后台整理"
                  : `已将 ${result.merged} 条整理为 ${result.groups} 组`,
              );
              refresh();
            }}
          >
            立即整理
          </Action>
        </div>
      }
    >
      <CardDescription>
        {selected
          ? `${selected.name} · 任务空闲时自动运行，单次最多 24 步。`
          : "尚未配置模型。同标题短记忆满 3 条时本地合并，手动整理从 2 条开始。"}{" "}
        {message}
      </CardDescription>
      {latest && (
        <div className="flex flex-wrap items-center gap-2">
          <Badge variant="secondary">
            {statuses[latest.status] || latest.status}
          </Badge>
          <CardDescription>
            {time(latest.started)} · {latest.model} · {latest.steps} 步 ·{" "}
            {latest.summary}
          </CardDescription>
          <Form
            title="最近整理记录"
            description="最近 10 次 Dream 运行与文件操作"
            trigger={
              <Button size="sm" variant="ghost">
                <History />
                运行记录
              </Button>
            }
            submit="关闭"
            onSave={async () => {
              report("");
            }}
          >
            {data.runs.map((r) => (
              <Item variant="outline" key={r.id}>
                <ItemContent>
                  <ItemTitle>
                    #{r.id} · {time(r.started)} · {statuses[r.status]} ·{" "}
                    {r.model}
                  </ItemTitle>
                  <ItemDescription className="line-clamp-none">
                    {r.summary}
                  </ItemDescription>
                  {r.actions.map((a, i) => (
                    <CardDescription key={i} className="wrap-anywhere">
                      {operations[a.action] || a.action} · {a.target || "/"}{" "}
                      {a.ok ? "" : "（失败）"}
                    </CardDescription>
                  ))}
                </ItemContent>
              </Item>
            ))}
          </Form>
        </div>
      )}
    </Panel>
  );
}
function Trash({ revision, refresh }: Live) {
  const [page, go] = useState(0);
  const [result, show] = useState<Listing>();
  const [err, fail] = useState("");
  useEffect(() => {
    const abort = new AbortController();
    show(undefined);
    fail("");
    api<Listing>("memory", { action: "trash", page }, abort.signal)
      .then((r) => {
        if (abort.signal.aborted) return;
        if (!r.items.length && page > 0) go(page - 1);
        else show(r);
      })
      .catch((e) => {
        if (!abort.signal.aborted) fail(String(e));
      });
    return () => abort.abort();
  }, [revision, page]);
  return (
    <Panel title="回收站与历史版本">
      {err ? (
        <Failure>{err}</Failure>
      ) : !result ? (
        <Loading />
      ) : !result.items.length ? (
        <Empty>暂无历史版本</Empty>
      ) : (
        result.items.map((m) => (
          <Item variant="outline" key={m.id}>
            <ItemMedia variant="icon">
              {m.folder ? <Folder /> : <FileText />}
            </ItemMedia>
            <ItemContent className="min-w-0 wrap-anywhere">
              <ItemTitle className="max-w-full">{m.path}</ItemTitle>
              <ItemDescription>
                {operations[m.action] || m.action} · {m.actor} ·{" "}
                {time(m.created)}
              </ItemDescription>
            </ItemContent>
            <ItemActions>
              <Form
                title="还原版本"
                description="可改名还原。若原文件存在，当前版本也会保留在回收站。"
                trigger={
                  <Button size="sm" variant="outline">
                    还原
                  </Button>
                }
                onSave={async (d) => {
                  await api("memory", {
                    action: "restore",
                    revision: m.id,
                    to: d.get("to"),
                    hash: m.hash,
                  });
                  refresh();
                }}
              >
                <Field label="还原路径">
                  <Input name="to" defaultValue={m.path} required />
                </Field>
              </Form>
            </ItemActions>
          </Item>
        ))
      )}
      {(page > 0 || result?.more) && (
        <div className="flex justify-end gap-2">
          <Button
            size="sm"
            variant="outline"
            disabled={!page}
            onClick={() => go(page - 1)}
          >
            上一页
          </Button>
          <Button
            size="sm"
            variant="outline"
            disabled={!result?.more}
            onClick={() => go(page + 1)}
          >
            下一页
          </Button>
        </div>
      )}
    </Panel>
  );
}
export default function Memory({
  models,
  ...live
}: Live & { models: Model[]; select: (id: number) => void }) {
  return (
    <>
      <Tabs defaultValue="files" className="min-w-0 gap-4">
        <TabsList className="h-auto max-w-full flex-wrap">
          <TabsTrigger value="files">文件夹</TabsTrigger>
          <TabsTrigger value="sources">记忆来源</TabsTrigger>
          <TabsTrigger value="trash">回收站</TabsTrigger>
          <TabsTrigger value="dream">
            <Moon />
            Dream 整理
          </TabsTrigger>
        </TabsList>
        <TabsContent value="files" className="min-w-0">
          <MemoryExplorer {...live} />
        </TabsContent>
        <TabsContent value="dream">
          <Dream models={models} {...live} />
        </TabsContent>
        <TabsContent value="sources">
          <Library kind="memory" {...live} />
        </TabsContent>
        <TabsContent value="trash">
          <Trash {...live} />
        </TabsContent>
      </Tabs>
      <Alert>
        <TriangleAlert />
        <AlertTitle>记忆可能错误、过时或互相矛盾</AlertTitle>
        <AlertDescription>
          以当前源码和可核实证据为准。外部编辑 Markdown 后请同步索引。
        </AlertDescription>
      </Alert>
    </>
  );
}
