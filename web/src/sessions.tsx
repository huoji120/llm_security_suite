import { useState } from "react";
import { Activity, Search, Trash2, MessageSquare, Play } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { FieldDescription } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Item, ItemContent, ItemDescription } from "@/components/ui/item";
import { Progress } from "@/components/ui/progress";
import {
  Table,
  TableHeader,
  TableHead,
  TableBody,
  TableRow,
  TableCell,
} from "@/components/ui/table";
import { ScrollArea } from "@/components/ui/scroll-area";
import { api, labels, time, type FindingCounts } from "./api";
import { Checkbox } from "@/components/ui/checkbox";
import { AgentChat, ContinueTask } from "./agent-chat";
import {
  Empty,
  Failure,
  FindingTags,
  Form,
  Loading,
  Panel,
  Status,
  useData,
  type Refresh,
} from "./common";

type Entry = {
  file: string;
  kind: "legacy" | "web";
  task_id?: number;
  project?: string;
  state: string;
  running?: number;
  used?: number;
  tokens?: number;
  minutes?: number;
  infinite?: number;
  model?: string;
  model_id?: number;
  detail?: string;
  updated: number;
  size?: number;
  finding_counts?: FindingCounts;
};

// Paused tasks split into a normal stop (budget reached — expected, just
// continue) and an abnormal interruption (source check, offline client — the
// detail text says what to fix). Badge tone follows the split.
const budgetStates = ["budget", "completed", "cancelled"];
export function pauseTone(v: Entry): string {
  if (!budgetStates.includes(v.state) && v.state !== "paused") return v.state;
  if (v.state === "budget") return "budget";
  return v.state === "paused" && v.detail ? "paused-warn" : "paused";
}
export function pauseLabel(v: Entry): string | undefined {
  if (v.state === "budget") return labels.budget;
  if (v.state !== "paused") return undefined;
  return v.detail ? "已暂停 · 需处理" : "已暂停";
}
type Member = {
  nickname?: string;
  model?: string;
  window?: number;
  name: string;
  state: string;
  activity: string;
  transport?: string;
  part: number;
  turn: number;
  completed: number;
  updated: number;
  requests: number;
  tokens: number;
  input: number;
  output: number;
  estimated: boolean;
  split_estimated: boolean;
  context: number;
  context_estimated: boolean;
  cached: number;
  cache_input: number;
  cache_reports: number;
  last_tools?: string;
  last_result?: string;
  compactions: number;
  summaries?: number;
  trims?: number;
};
type Snapshot = {
  history_bytes?: number;
  agent_limit?: number;
  state: string;
  task_id: number;
  model: string;
  window: number;
  threshold: number;
  trim_threshold?: number;
  trim_interval?: number;
  saved: number;
  legacy_tokens?: number;
  workspace?: string;
  members: Member[];
  events: { name: string; at: number; action: string }[] | null;
  parts: number;
  elapsed_ms: number;
  call_count: number;
};
const token = (n: number, estimated = false) =>
  `${estimated ? "≈ " : ""}${n.toLocaleString()}`;
const percent = (n: number, d: number) => `${((n / d) * 100).toFixed(1)}%`;
export function SessionContext({
  task,
  member,
  live,
}: {
  task: number;
  member: string;
  live: boolean;
}) {
  const { data, error } = useData<Snapshot>(
    `sessions/web/review-${task}.json`,
    0,
    live ? 1800 : 0,
  );
  if (!data) return <Loading error={error} />;
  const m = data.members.find((m) => m.name === member);
  if (!m) return <CardDescription>等待 {member} 的会话数据</CardDescription>;
  const window = m.window || data.window;
  const usage =
    m.context && window ? Math.min(100, (100 * m.context) / window) : 0;
  const events = data.events
    ?.filter((e) => e.name === member)
    .slice(-5)
    .reverse();
  const stats = [
    ["缓存命中率", m.cache_input ? percent(m.cached, m.cache_input) : "未上报"],
    ["累计 Token", token(m.tokens, m.estimated)],
    [
      "输入 / 输出",
      `${token(m.input, m.split_estimated)} / ${token(m.output, m.split_estimated)}`,
    ],
    ["请求次数", token(m.requests)],
    [
      "压缩 / 总结 / 裁剪",
      `${m.compactions || 0} / ${m.summaries || 0} / ${m.trims || 0}`,
    ],
  ];
  const seconds = Math.floor(data.elapsed_ms / 1000);
  return (
    <div className="grid min-w-0 gap-4 text-[13px]">
      {error && <Failure>{error}</Failure>}
      <div className="grid min-w-0 gap-1">
        <div className="flex flex-wrap items-center justify-between gap-1">
          <strong className="font-medium wrap-anywhere">
            {m.nickname ? `${m.nickname} · ${m.name}` : m.name}
          </strong>
          <span className="text-xs text-muted-foreground">
            {m.model || data.model}
          </span>
        </div>
        <CardDescription className="wrap-anywhere">
          {m.activity || "等待分配"}
          {m.transport && ` · ${m.transport}`}
        </CardDescription>
      </div>
      <div className="grid gap-2 tabular-nums">
        <div className="flex items-center justify-between">
          <span>上下文占用</span>
          <span className="font-semibold text-primary">
            {usage ? `${usage.toFixed(1)}%` : "—"}
          </span>
        </div>
        <Progress aria-label="上下文占用" value={usage} className="h-1" />
        <CardDescription className="text-xs">
          {m.context ? token(m.context, m.context_estimated) : "—"} /{" "}
          {window ? token(window) : "未知上限"} Token
        </CardDescription>
      </div>
      <dl className="grid gap-2">
        {stats.map(([key, value]) => (
          <div
            key={key}
            className="flex flex-wrap justify-between gap-x-2 gap-y-0.5"
          >
            <dt className="text-muted-foreground">{key}</dt>
            <dd className="text-right tabular-nums">{value}</dd>
          </div>
        ))}
      </dl>
      <div className="flex flex-wrap justify-between gap-2 border-t pt-3 text-xs text-muted-foreground">
        <span>全队工具调用 {token(data.call_count)} 次</span>
        <span>
          运行 {seconds >= 3600 ? `${Math.floor(seconds / 3600)} 小时 ` : ""}
          {Math.floor(seconds / 60) % 60} 分 {seconds % 60} 秒
        </span>
      </div>
      {!!events?.length && (
        <div className="grid min-w-0 gap-2 border-t pt-3">
          <CardTitle className="text-sm">最近活动</CardTitle>
          {events.map((e, i) => (
            <div
              className="flex min-w-0 items-baseline justify-between gap-3 text-xs"
              key={`${e.at}:${i}`}
            >
              <span className="wrap-anywhere">{e.action}</span>
              <time className="shrink-0 text-muted-foreground tabular-nums">
                {new Date(e.at * 1000).toLocaleTimeString("zh-CN", {
                  hour12: false,
                })}
              </time>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}

function Monitor({ path, live }: { path: string; live: boolean }) {
  const { data, error } = useData<Snapshot>(path, 0, live ? 1500 : 0);
  if (!data) return <Loading error={error} />;
  const old = data.state === "history",
    members = data.members;
  const active =
    data.state === "running"
      ? members.filter((m) => m.state === "running").length
      : 0;
  const sum = (key: "tokens" | "cached" | "cache_input") =>
    members.reduce((v, m) => v + m[key], 0);
  const stats = [
    [
      "运行中 Agent",
      `${active} / ${members.length}${data.agent_limit ? ` · 上限 ${data.agent_limit}` : ""}`,
    ],
    [
      "累计 Token",
      old
        ? (data.legacy_tokens?.toLocaleString() ?? "未上报")
        : token(
            sum("tokens"),
            members.some((m) => m.estimated),
          ),
    ],
    [
      "缓存命中率",
      sum("cache_input")
        ? percent(sum("cached"), sum("cache_input"))
        : "未上报",
    ],
    ["工具调用", data.call_count.toLocaleString()],
  ];
  return (
    <div className="grid min-w-0 grid-cols-1 gap-4">
      {error && <Failure>{error}</Failure>}
      <div className="flex flex-wrap items-center gap-3">
        <Status value={data.state} />
        <CardDescription className="wrap-anywhere">
          {old
            ? data.workspace
            : `${data.model} · ${data.parts} 个片段 · 已运行 ${Math.floor(data.elapsed_ms / 1000)} 秒`}
        </CardDescription>
      </div>
      <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
        {stats.map(([label, value]) => (
          <Card key={label} className="py-3">
            <CardHeader className="gap-2 px-4">
              <CardDescription>{label}</CardDescription>
              <CardTitle className="tabular-nums">{value}</CardTitle>
            </CardHeader>
          </Card>
        ))}
      </div>
      <Table>
        <TableHeader>
          <TableRow>
            {[
              "成员",
              "当前 / 最后动作",
              "上下文占用",
              "缓存命中",
              "累计 Token",
              "输入 / 输出",
            ].map((k) => (
              <TableHead key={k}>{k}</TableHead>
            ))}
          </TableRow>
        </TableHeader>
        <TableBody>
          {members.map((m, i) => (
            <TableRow key={i}>
              <TableCell>
                <div className="grid gap-1">
                  {m.nickname ? `${m.nickname} · ${m.name}` : m.name}
                  {m.model && <CardDescription>{m.model}</CardDescription>}
                  <Status
                    value={
                      data.state !== "running" && m.state === "running"
                        ? data.state
                        : m.state
                    }
                  />
                </div>
              </TableCell>
              <TableCell className="min-w-44 max-w-72 whitespace-normal wrap-anywhere">
                <div>{m.activity || "等待分配"}</div>
                <CardDescription className="text-xs">
                  {m.part > 0 && `片段 ${m.part} · `}第 {m.turn} 轮
                  {m.transport && ` · ${m.transport}`}
                </CardDescription>
                {m.last_tools && m.activity !== m.last_tools && (
                  <CardDescription className="text-xs">
                    上次工具：{m.last_tools}
                  </CardDescription>
                )}
                {m.last_result && (
                  <CardDescription
                    className="line-clamp-3 text-xs"
                    title={m.last_result}
                  >
                    {m.last_result}
                  </CardDescription>
                )}
                {m.updated > 0 && (
                  <CardDescription className="text-xs">
                    {time(m.updated)}
                  </CardDescription>
                )}
              </TableCell>
              <TableCell>
                {m.context > 0 ? (
                  <div className="grid min-w-32 gap-2">
                    <span>
                      {token(m.context, m.context_estimated)} /{" "}
                      {data.window
                        ? token(m.window || data.window)
                        : "未知上限"}
                    </span>
                    {data.window > 0 && (
                      <Progress
                        aria-label="上下文占用"
                        value={Math.min(
                          100,
                          (m.context / (m.window || data.window)) * 100,
                        )}
                      />
                    )}
                  </div>
                ) : (
                  "—"
                )}
              </TableCell>
              <TableCell>
                {m.cache_input ? (
                  <>
                    {" "}
                    {percent(m.cached, m.cache_input)}
                    <CardDescription className="text-xs">
                      {token(m.cached)} / {token(m.cache_input)}
                    </CardDescription>
                    <CardDescription className="text-xs">
                      {m.cache_reports} / {m.requests} 次上报
                    </CardDescription>
                  </>
                ) : (
                  "未上报"
                )}
              </TableCell>
              <TableCell>{old ? "—" : token(m.tokens, m.estimated)}</TableCell>
              <TableCell>
                {old
                  ? "—"
                  : `${token(m.input, m.split_estimated)} / ${token(m.output, m.split_estimated)}`}
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <FieldDescription>
        {old
          ? "旧版快照只读，不会把历史工具调用重新提交给模型。"
          : "上下文为当前或最近一次请求的输入与生成总量。≈ 表示估算；命中率仅统计同时上报缓存和输入 Token 的请求，不包含未上报的轮次。"}
      </FieldDescription>
      {!old && (
        <FieldDescription>
          压缩：{data.threshold ? `${token(data.threshold)} Token` : "仅超限时"}{" "}
          · 服务端 {members.reduce((n, m) => n + (m.compactions || 0), 0)} 次 ·
          客户端总结 {members.reduce((n, m) => n + (m.summaries || 0), 0)} 次 ·
          裁剪 {members.reduce((n, m) => n + (m.trims || 0), 0)} 次
          {!!data.trim_threshold &&
            `（${token(data.trim_threshold)} Token 起，每新增 ${token(data.trim_interval || 0)} Token 再检查）`}
        </FieldDescription>
      )}
      {!old && !!data.history_bytes && (
        <SessionHistory
          task={data.task_id}
          bytes={data.history_bytes}
          members={members}
        />
      )}
      <CardTitle>{old ? "历史论坛主题" : "最近活动"}</CardTitle>
      {data.events?.length ? (
        <ScrollArea className="h-48">
          {data.events
            .slice()
            .reverse()
            .map((e, i) => (
              <Item key={i} size="sm">
                <Badge variant="outline">{e.name}</Badge>
                <ItemContent className="min-w-32 wrap-anywhere">
                  {e.action}
                </ItemContent>
                <ItemDescription>{time(e.at)}</ItemDescription>
              </Item>
            ))}
        </ScrollArea>
      ) : (
        <CardDescription>暂无活动</CardDescription>
      )}
    </div>
  );
}
type HistoryEvent = {
  type: string;
  time: number;
  member: number;
  round: number;
  method?: string;
  before?: number;
  after?: number;
  messages?: {
    role?: string;
    type?: string;
    name?: string;
    content?: string;
    arguments?: string;
    call_id?: string;
  }[];
};
function SessionHistory({
  task,
  bytes,
  members,
}: {
  task: number;
  bytes: number;
  members: Member[];
}) {
  const [open, toggle] = useState(false),
    [pages, page] = useState<number[]>([0]);
  const offset = pages.at(-1)!;
  const { data, error } = useData<{
    events: HistoryEvent[];
    next: number;
    more: boolean;
  }>(open ? `tasks/${task}/history?offset=${offset}` : "", 0);
  return (
    <div className="grid min-w-0 gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <Button
          size="sm"
          variant="outline"
          aria-expanded={open}
          onClick={() => toggle(!open)}
        >
          {open ? "收起会话历史" : "查看会话历史"}
        </Button>
        <span className="text-xs text-muted-foreground">
          review-{task}.jsonl · {(bytes / 1024).toFixed(1)} KiB
        </span>
        {open && (
          <>
            <Button
              size="sm"
              variant="outline"
              disabled={!offset}
              onClick={() => page(pages.slice(0, -1))}
            >
              上一页
            </Button>
            <Button
              size="sm"
              variant="outline"
              disabled={!data || (!data.more && data.next >= bytes)}
              onClick={() => data && page([...pages, data.next])}
            >
              下一页
            </Button>
          </>
        )}
      </div>
      {open &&
        (!data ? (
          <Loading error={error} />
        ) : (
          <div
            key={offset}
            className="grid max-h-[50dvh] min-w-0 gap-3 overflow-auto border p-3 text-sm"
          >
            {data.events.map((ev, i) => (
              <section className="grid min-w-0 gap-1" key={i}>
                <span className="text-xs text-muted-foreground">
                  {members[ev.member]?.nickname ||
                    members[ev.member]?.name ||
                    `成员 ${ev.member}`}{" "}
                  · 第 {ev.round} 轮 · {time(ev.time)}
                </span>
                {ev.type === "compaction" && (
                  <div className="border-y py-2 text-center text-primary">
                    上下文已压缩 · {ev.method} · {ev.before} → {ev.after} 条消息
                  </div>
                )}
                {ev.messages?.map((m, j) => (
                  <details key={j} className="min-w-0">
                    <summary className="cursor-pointer truncate py-1">
                      {m.role || m.type} {m.name} ·{" "}
                      {(m.content || m.arguments || m.call_id || "").slice(
                        0,
                        120,
                      )}
                    </summary>
                    <pre className="max-h-80 overflow-auto bg-muted p-2 text-xs whitespace-pre-wrap wrap-anywhere">
                      {JSON.stringify(m, null, 2)}
                    </pre>
                  </details>
                ))}
              </section>
            ))}
          </div>
        ))}
    </div>
  );
}
export function SessionInspector({
  task,
  entry,
}: {
  task?: number;
  entry?: Entry;
}) {
  const file = entry?.file || `review-${task}.json`;
  const path = `sessions/${entry?.kind || "web"}/${encodeURIComponent(file)}`;
  return (
    <Dialog>
      <DialogTrigger asChild>
        <Button variant="outline" size="sm">
          <Activity />
          {entry ? "载入" : "会话监控"}
        </Button>
      </DialogTrigger>
      <DialogContent className="max-h-[92dvh] overflow-y-auto sm:max-w-6xl">
        <DialogHeader>
          <DialogTitle>会话详情</DialogTitle>
          <DialogDescription className="wrap-anywhere">
            {file}
          </DialogDescription>
        </DialogHeader>
        <Monitor
          path={path}
          live={!entry || entry.state === "running" || entry.state === "queued"}
        />
      </DialogContent>
    </Dialog>
  );
}
export function Sessions({
  revision,
  refresh,
  select,
}: {
  revision: number;
  refresh: Refresh;
  select: (id: number) => void;
}) {
  const [q, search] = useState(""),
    [page, setPage] = useState(0),
    [chosen, choose] = useState<Set<string>>(new Set());
  const { data, error } = useData<Entry[]>("sessions", revision, 4000);
  if (!data) return <Loading error={error} />;
  const key = (v: Entry) => `${v.kind}/${v.file}`;
  const locked = (v: Entry) => ["running", "queued"].includes(v.state);
  const matches = data.filter((v) =>
    [v.file, v.project, v.model]
      .join(" ")
      .toLowerCase()
      .includes(q.toLowerCase()),
  );
  const last = Math.max(Math.ceil(matches.length / 20) - 1, 0),
    n = Math.min(page, last);
  const visible = matches.slice(n * 20, n * 20 + 20),
    available = visible.filter((v) => !locked(v));
  const selected = data.filter((v) => chosen.has(key(v)) && !locked(v));
  const all =
      available.length > 0 && available.every((v) => chosen.has(key(v))),
    some = available.some((v) => chosen.has(key(v)));
  function toggle(k: string, on: boolean) {
    choose((old) => {
      const next = new Set(old);
      if (on) next.add(k);
      else next.delete(k);
      return next;
    });
  }
  return (
    <Panel
      title={`JSON 会话 · ${matches.length}`}
      action={
        <div className="flex flex-wrap items-center gap-2">
          {selected.length > 0 && (
            <Form
              title={`批量删除 ${selected.length} 个会话`}
              description="永久删除选中的 JSON 文件与关联 JSONL 历史，不删除任务、论坛或记忆。运行中或排队中的会话不可删除；提交时再次检查。"
              submit="确认批量删除"
              trigger={
                <Button variant="destructive" size="sm">
                  <Trash2 />
                  删除所选 ({selected.length})
                </Button>
              }
              onSave={async () => {
                await api("sessions/delete", {
                  confirm: true,
                  items: selected.map((v) => ({ kind: v.kind, file: v.file })),
                });
                choose(new Set());
                refresh();
              }}
            >
              <ScrollArea className="max-h-52 [&_[data-slot=scroll-area-viewport]]:max-h-52">
                <div className="grid gap-1">
                  {selected.map((v) => (
                    <FieldDescription key={key(v)} className="wrap-anywhere">
                      {v.kind}/{v.file}
                    </FieldDescription>
                  ))}
                </div>
              </ScrollArea>
            </Form>
          )}
          {chosen.size > 0 && (
            <Button size="sm" variant="ghost" onClick={() => choose(new Set())}>
              清除选择
            </Button>
          )}
          <Button
            size="sm"
            variant="outline"
            disabled={!n}
            onClick={() => setPage(n - 1)}
          >
            上一页
          </Button>
          <Button
            size="sm"
            variant="outline"
            disabled={n === last}
            onClick={() => setPage(n + 1)}
          >
            下一页
          </Button>
        </div>
      }
    >
      {error && <Failure>{error}</Failure>}
      <div className="flex items-center gap-2">
        <Search className="size-4 text-muted-foreground" />
        <Input
          type="search"
          placeholder="搜索项目、模型、JSON 文件名"
          aria-label="搜索会话"
          value={q}
          onChange={(e) => {
            search(e.target.value);
            setPage(0);
          }}
        />
      </div>
      <FieldDescription>
        暂停后可手动继续。每页 20 项，支持跨页选择，每次最多删除 200
        项。运行和排队中不可选；旧版只提供历史回看。
      </FieldDescription>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead className="w-10">
              <Checkbox
                aria-label="选择本页可删除会话"
                checked={all ? true : some ? "indeterminate" : false}
                disabled={!available.length}
                onCheckedChange={(v) =>
                  choose((old) => {
                    const next = new Set(old);
                    for (const item of available) {
                      if (v === true) next.add(key(item));
                      else next.delete(key(item));
                    }
                    return next;
                  })
                }
              />
            </TableHead>
            <TableHead>状态</TableHead>
            <TableHead>项目 / 会话</TableHead>
            <TableHead>模型</TableHead>
            <TableHead>漏洞</TableHead>
            <TableHead>Token</TableHead>
            <TableHead>更新时间</TableHead>
            <TableHead className="text-right">操作</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {!visible.length && (
            <TableRow>
              <TableCell colSpan={8}>
                <Empty>暂无匹配的会话</Empty>
              </TableCell>
            </TableRow>
          )}
          {visible.map((v) => {
            const path = `sessions/${v.kind}/${encodeURIComponent(v.file)}`;
            return (
              <TableRow
                key={key(v)}
                data-state={chosen.has(key(v)) ? "selected" : undefined}
              >
                <TableCell>
                  <Checkbox
                    aria-label={`选择 ${v.file}`}
                    checked={chosen.has(key(v)) && !locked(v)}
                    disabled={locked(v)}
                    onCheckedChange={(checked) =>
                      toggle(key(v), checked === true)
                    }
                  />
                </TableCell>
                <TableCell>
                  <Status value={pauseTone(v)} label={pauseLabel(v)} />
                </TableCell>
                <TableCell>
                  <div className="font-medium">
                    {v.project || "历史会话"}
                    {v.task_id && ` #${v.task_id}`}
                  </div>
                  <FieldDescription className="break-all">
                    {v.file}
                  </FieldDescription>
                  {v.state === "paused" && v.detail && (
                    <FieldDescription className="mt-1 break-all text-orange-600 dark:text-orange-400">
                      {v.detail}
                    </FieldDescription>
                  )}
                </TableCell>
                <TableCell>{v.model || "—"}</TableCell>
                <TableCell>
                  <FindingTags counts={v.finding_counts} />
                </TableCell>
                <TableCell className="tabular-nums">
                  {v.used?.toLocaleString() ?? "—"}
                </TableCell>
                <TableCell>{time(v.updated)}</TableCell>
                <TableCell>
                  <div className="ml-auto grid w-max grid-cols-[5rem_7.5rem_6rem_6.5rem_2rem] items-center gap-2 [&>button:disabled]:bg-muted [&>button:disabled]:text-muted-foreground [&>button:disabled]:opacity-50">
                    <SessionInspector entry={v} />
                    {v.task_id ? (
                      <>
                        <AgentChat task={v.task_id} />
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={() => select(v.task_id!)}
                        >
                          任务详情
                        </Button>
                      </>
                    ) : (
                      <>
                        <Button disabled size="sm" variant="outline">
                          <MessageSquare /> Agent 对话
                        </Button>
                        <Button disabled variant="outline" size="sm">
                          任务详情
                        </Button>
                      </>
                    )}
                    {v.task_id && !locked(v) ? (
                      <ContinueTask
                        task={{
                          id: v.task_id,
                          state: v.state,
                          used: v.used || 0,
                          tokens: v.tokens ?? 0,
                          minutes: v.minutes ?? 0,
                          model_id: v.model_id ?? 0,
                          infinite: v.infinite ?? 0,
                        }}
                        refresh={() => {
                          refresh();
                          select(v.task_id!);
                        }}
                      />
                    ) : (
                      <Button disabled size="sm" variant="outline">
                        <Play />
                        继续运行
                      </Button>
                    )}
                    <Form
                      title="删除会话"
                      description={`永久删除 ${v.file} 和关联 JSONL 历史，网页任务、论坛和知识不删除。`}
                      submit="确认删除"
                      trigger={
                        <Button
                          size="icon-sm"
                          variant="ghost"
                          disabled={locked(v)}
                          aria-label={`删除 ${v.file}`}
                        >
                          <Trash2 />
                        </Button>
                      }
                      onSave={async () => {
                        await api(`${path}/delete`, { confirm: v.file });
                        toggle(key(v), false);
                        refresh();
                      }}
                    >
                      {null}
                    </Form>
                  </div>
                </TableCell>
              </TableRow>
            );
          })}
        </TableBody>
      </Table>
      <FieldDescription>
        第 {n + 1} / {last + 1} 页 · 已选 {selected.length} 项
      </FieldDescription>
    </Panel>
  );
}
