import { useState } from "react";
import { ProjectForum } from "./project-forum";
import { useSelection } from "./selection";
import { ChatMarkdown, CopyText } from "./chat-markdown";
import {
  ArrowLeft,
  FileText,
  MessagesSquare,
  PanelRight,
  Search,
  Upload,
} from "lucide-react";
import {
  Dialog,
  DialogTrigger,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from "@/components/ui/dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
  CardFooter,
} from "@/components/ui/card";
import { FieldDescription } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  Item,
  ItemContent,
  ItemTitle,
  ItemDescription,
  ItemActions,
} from "@/components/ui/item";
import { Progress } from "@/components/ui/progress";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Separator } from "@/components/ui/separator";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import {
  api,
  time,
  labels,
  type Detail,
  type Finding,
  type Note,
  type State,
  type Task,
} from "./api";
import {
  Action,
  Choice,
  Empty,
  Failure,
  Field,
  FindingTags,
  Form,
  Loading,
  Pagination,
  Panel,
  Status,
  useData,
  usePagination,
  type Refresh,
} from "./common";
import { NewTask } from "./setup";
import { SessionInspector, SessionContext } from "./sessions";
import {
  Conversation,
  MemberPicker,
  agentName,
  ContinueTask,
} from "./agent-chat";

type Live = { revision: number; refresh: Refresh };
export function TaskList({
  state,
  select,
  project,
  refresh,
  previous,
  next,
}: {
  state: State;
  select: (id: number) => void;
  project: number;
  refresh: Refresh;
  previous?: Refresh;
  next?: Refresh;
}) {
  const locked = (t: Task) => t.state === "running" || t.state === "queued";
  const selection = useSelection(
    "tasks",
    state.tasks.filter((t) => !locked(t)).map((t) => t.id),
    refresh,
    project,
  );
  return (
    <Panel
      title="任务列表"
      action={
        <>
          {selection.actions}
          <Button
            size="sm"
            variant="outline"
            disabled={!previous}
            onClick={previous}
          >
            上一页
          </Button>
          <Button size="sm" variant="outline" disabled={!next} onClick={next}>
            下一页
          </Button>
        </>
      }
    >
      {selection.error}
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead className="w-10">{selection.header}</TableHead>
            <TableHead>任务 / 项目</TableHead>
            <TableHead>类型</TableHead>
            <TableHead>模型 · Agent</TableHead>
            <TableHead>状态</TableHead>
            <TableHead>漏洞</TableHead>
            <TableHead>Token 用量</TableHead>
            <TableHead>调用次数</TableHead>
            <TableHead>创建时间</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {!state.tasks.length && (
            <TableRow>
              <TableCell colSpan={9}>
                <Empty>还没有扫描任务</Empty>
              </TableCell>
            </TableRow>
          )}
          {state.tasks.map((t) => (
            <TableRow
              key={t.id}
              data-state={selection.chosen.has(t.id) ? "selected" : undefined}
              className="cursor-pointer"
              onClick={() => select(t.id)}
            >
              <TableCell onClick={(e) => e.stopPropagation()}>
                {selection.checkbox(t.id, locked(t))}
              </TableCell>
              <TableCell>
                <Button variant="link" className="px-0">
                  #{t.id}{" "}
                  {state.projects.find((p) => p.id === t.project_id)?.name}
                </Button>
              </TableCell>
              <TableCell>
                {labels[t.kind]}
                <CardDescription>
                  {labels[t.origin]} ·{" "}
                  {t.source_type === "local"
                    ? "本地目录"
                    : t.sha.slice(0, 8) || "HEAD"}
                  {t.infinite ? " · 无限模式" : ""}
                </CardDescription>
              </TableCell>
              <TableCell>
                {state.models.find((m) => m.id === t.model_id)?.name} · 上限{" "}
                {t.agents}
              </TableCell>
              <TableCell>
                <Status value={t.state} />
              </TableCell>
              <TableCell>
                <FindingTags counts={t.finding_counts} />
              </TableCell>
              <TableCell>
                <Usage t={t} />
              </TableCell>
              <TableCell>
                <CallUsage t={t} />
              </TableCell>
              <TableCell>{time(t.created)}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <FieldDescription>
        表头选择本页；全选全部页按当前项目筛选。运行和排队中的任务请先停止。
      </FieldDescription>
    </Panel>
  );
}
function Usage({ t }: { t: Task }) {
  return (
    <div className="grid gap-2">
      <CardDescription className="tabular-nums">
        {t.used.toLocaleString()} /{" "}
        {t.tokens === 0 ? "不限额" : t.tokens.toLocaleString()}
      </CardDescription>
      {t.tokens > 0 && (
        <Progress
          aria-label="Token 用量"
          value={Math.min(100, (t.used / t.tokens) * 100)}
        />
      )}
    </div>
  );
}
function CallUsage({ t }: { t: Task }) {
  return (
    <div className="grid gap-2">
      <CardDescription className="tabular-nums">
        {t.calls_used.toLocaleString()} /{" "}
        {t.calls_limit === 0 ? "不限额" : t.calls_limit.toLocaleString()}
      </CardDescription>
      {t.calls_limit > 0 && (
        <Progress
          aria-label="工具调用用量"
          value={Math.min(100, (t.calls_used / t.calls_limit) * 100)}
        />
      )}
    </div>
  );
}
type Report = {
  id: number;
  author: string;
  nickname?: string;
  created: number;
  round: number;
  part: number;
  title: string;
  body: string;
  post_id?: number;
};
function ReportReader({ task }: { task: number }) {
  const [pages, page] = useState<number[]>([]);
  const { data, error } = useData<{ report?: Report; more: boolean }>(
    `tasks/${task}/reports?before=${pages.at(-1) || 0}`,
    0,
  );
  const report = data?.report;
  if (!data) return <Loading error={error} />;
  if (!report) return <Empty>暂无成功提交的审查报告</Empty>;
  return (
    <>
      <div className="flex flex-wrap items-center gap-2 text-sm">
        <span className="min-w-0 flex-1 text-muted-foreground">
          {report.nickname || report.author} ·{" "}
          {report.part === 0 ? "汇总 · " : ""}第 {report.round} 轮 ·{" "}
          {time(report.created)}
          {report.post_id && ` · 帖子 #${report.post_id}`}
        </span>
        <CopyText
          label="复制报告"
          text={`# ${report.title}\n\n${report.body}`}
        />
        <Button
          variant="outline"
          size="sm"
          disabled={!pages.length}
          onClick={() => page(pages.slice(0, -1))}
        >
          较新
        </Button>
        <Button
          variant="outline"
          size="sm"
          disabled={!data.more}
          onClick={() => page([...pages, report.id])}
        >
          较早
        </Button>
      </div>
      <article
        key={report.id}
        className="min-h-0 overflow-y-auto border-t pt-4 pr-3 text-sm leading-7"
      >
        <h2 className="mb-4 text-xl font-semibold wrap-anywhere">
          {report.title}
        </h2>
        <ChatMarkdown text={report.body} />
      </article>
    </>
  );
}
function Execution({
  state,
  data,
  member,
}: {
  state: State;
  data: Detail;
  member: number;
}) {
  const t = data.task[0];
  return (
    <div className="grid min-w-0 grid-cols-1 gap-4 p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <CardTitle>上下文</CardTitle>
        {!!t.session_hash && <SessionInspector task={t.id} />}
      </div>
      {t.session_hash ? (
        <SessionContext
          task={t.id}
          member={agentName(member)}
          live={t.state === "running"}
        />
      ) : (
        <CardDescription>
          {t.state === "queued" ? "等待客户端领取任务" : "暂无会话指标"}
        </CardDescription>
      )}
      <Separator />
      <Tabs defaultValue="details" className="min-w-0">
        <TabsList className="w-full">
          <TabsTrigger value="details">任务信息</TabsTrigger>
          <TabsTrigger value="notes">命中知识</TabsTrigger>
          <TabsTrigger value="calls">工具调用</TabsTrigger>
        </TabsList>
        <TabsContent
          value="details"
          className="grid min-w-0 gap-2 pt-1 text-sm"
        >
          <CardDescription>
            {labels[t.kind]} · {labels[t.origin]} · 提示词 v{t.prompt_id}
          </CardDescription>
          <CardDescription className="wrap-anywhere">
            {t.source_type === "local"
              ? "本地目录"
              : t.source_type === "network"
                ? "内网扫描"
                : t.sha || "尚未获取提交"}
            {t.client_id && ` · 客户端 #${t.client_id}`}
          </CardDescription>
          <CardDescription className="wrap-anywhere">
            主模型 {state.models.find((m) => m.id === t.model_id)?.name} · 成员{" "}
            {data.members.length}/{t.agents}
          </CardDescription>
          <div className="flex flex-wrap justify-between gap-2">
            <span>全队预算</span>
            <span>{t.minutes === 0 ? "不限时" : `${t.minutes} 分钟`}</span>
          </div>
          <Usage t={t} />
        </TabsContent>
        <TabsContent value="notes">
          {!data.recommendations.length && <Empty>暂无推荐</Empty>}
          {data.recommendations.map((n) => (
            <Item size="sm" key={n.id}>
              <ItemTitle className="wrap-anywhere">
                <Badge variant="outline">{labels[n.kind]}</Badge>
                {n.title}
              </ItemTitle>
            </Item>
          ))}
        </TabsContent>
        <TabsContent value="calls">
          {!data.calls.length ? (
            <Empty>暂无调用</Empty>
          ) : (
            <ScrollArea className="h-80">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead>成员</TableHead>
                    <TableHead>最近调用</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {data.calls.map((c) => (
                    <TableRow key={c.id}>
                      <TableCell>{c.author}</TableCell>
                      <TableCell title={c.call_id}>{c.tool}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </ScrollArea>
          )}
        </TabsContent>
      </Tabs>
    </div>
  );
}
export function TaskPage({
  state,
  id,
  back,
  select,
  refresh,
  revision,
  guardian = false,
}: Live & {
  state: State;
  id: number;
  back: Refresh;
  select: (id: number) => void;
  guardian?: boolean;
}) {
  const [member, selectMember] = useState(0);
  const [info, toggleInfo] = useState(false);
  const [hideContext, setHideContext] = useState(false);
  const { data, error } = useData<Detail>(
    `tasks/${id}?summary=1`,
    revision,
    1500,
  );
  if (!data) return <Loading error={error} />;
  const t = data.task[0];
  if (!t) return <Empty>任务不存在</Empty>;
  const running = ["queued", "running"].includes(t.state);
  const current = data.members.find((m) => m.name === agentName(member));
  const working = data.members.filter(
    (m) => m.name !== "主 Agent" && m.state === "running",
  ).length;
  const projectName =
    state.projects.find((p) => p.id === t.project_id)?.name ||
    data.project_name ||
    (t.source_type === "network" ? "内网扫描" : `项目 #${t.project_id}`);
  const progress =
    current?.state === "completed"
      ? "空闲"
      : t.state === "paused"
        ? "暂停"
        : t.state === "running" && current?.state === "waiting"
          ? "等待中"
          : t.state === "running" && current?.state === "running"
            ? "工作中"
            : "空闲";
  return (
    <>
      <div className="flex shrink-0 flex-wrap items-center gap-x-2 gap-y-1 border-b px-3 py-2 lg:pr-4 lg:pl-5">
        <Button
          variant="ghost"
          size="icon-sm"
          onClick={back}
          aria-label="返回"
          title="返回"
        >
          <ArrowLeft />
        </Button>
        <h1 className="min-w-0 flex-1 truncate text-base font-semibold tracking-tight sm:flex-none sm:max-w-[35%]">
          #{id} · {projectName}
        </h1>
        <div className="ml-auto flex flex-wrap items-center gap-2 text-xs">
          <span className="hidden text-muted-foreground xl:inline">任务</span>
          <Status value={t.state} />
          <span className="hidden text-muted-foreground xl:inline">
            当前成员
          </span>
          <Badge
            aria-label={`当前成员：${progress}`}
            variant={progress === "工作中" ? "default" : "outline"}
          >
            {progress}
          </Badge>
        </div>
        <div className="flex w-full flex-wrap items-center gap-1 sm:w-auto">
          <Button
            variant="ghost"
            size="icon-sm"
            className="hidden lg:inline-flex"
            aria-label={hideContext ? "显示上下文" : "收起上下文"}
            title={hideContext ? "显示上下文" : "收起上下文"}
            aria-expanded={!hideContext}
            onClick={() => setHideContext((v) => !v)}
          >
            <PanelRight />
          </Button>
          <Button
            variant={info ? "secondary" : "outline"}
            size="sm"
            className="lg:hidden"
            aria-pressed={info}
            onClick={() => toggleInfo(!info)}
          >
            <PanelRight />
            {info ? "返回对话" : "上下文"}
          </Button>
          {!guardian && (
            <>
              <Dialog>
                <DialogTrigger asChild>
                  <Button variant="ghost" size="sm">
                    <FileText />
                    审查报告
                  </Button>
                </DialogTrigger>
                <DialogContent className="flex max-h-[90dvh] min-w-0 flex-col overflow-hidden sm:max-w-[min(94vw,72rem)]">
                  <DialogHeader>
                    <DialogTitle>任务 #{id} · 审查报告</DialogTitle>
                    <DialogDescription>
                      全部成员成功提交的报告，最新提交在前。
                    </DialogDescription>
                  </DialogHeader>
                  <ReportReader task={id} />
                </DialogContent>
              </Dialog>
              <Dialog>
                <DialogTrigger asChild>
                  <Button variant="ghost" size="sm">
                    <MessagesSquare />
                    项目论坛
                  </Button>
                </DialogTrigger>
                <DialogContent className="max-h-[94dvh] overflow-y-auto sm:max-w-[min(96vw,90rem)]">
                  <DialogHeader>
                    <DialogTitle>任务 #{id} · 项目论坛</DialogTitle>
                    <DialogDescription>
                      当前项目的共享讨论，发帖会标记本任务。
                    </DialogDescription>
                  </DialogHeader>
                  <ProjectForum
                    pid={t.project_id}
                    task={id}
                    refresh={refresh}
                    revision={revision}
                  />
                </DialogContent>
              </Dialog>
            </>
          )}
          {running && (
            <Action
              run={async () => {
                await api(`tasks/${id}/pause`, {});
                refresh();
              }}
            >
              暂停
            </Action>
          )}
          {!running && (t.state !== "completed" || !!t.session_hash) && (
            <ContinueTask task={t} refresh={refresh} />
          )}
          {running ? (
            <Action
              danger
              run={async () => {
                await api(`tasks/${id}/cancel`, {});
                refresh();
              }}
            >
              停止任务
            </Action>
          ) : !guardian ? (
            <NewTask state={state} select={select} again={t} />
          ) : (
            <Button variant="outline" size="sm" onClick={back}>
              <ArrowLeft />
              返回扫描任务
            </Button>
          )}
        </div>
      </div>
      {error ? (
        <Failure>{error}</Failure>
      ) : (
        t.detail && (
          <div
            role="status"
            className="max-h-24 shrink-0 overflow-y-auto border-b bg-muted/50 px-5 py-2 text-sm text-muted-foreground wrap-anywhere"
          >
            {t.detail}
          </div>
        )
      )}
      <div
        className={`grid min-h-0 min-w-0 flex-1 grid-cols-1 grid-rows-[minmax(0,1fr)] ${hideContext ? "" : "lg:grid-cols-[minmax(0,1fr)_clamp(19rem,25vw,22rem)]"}`}
      >
        <section
          aria-label="Agent 对话"
          className={`${info ? "hidden lg:flex" : "flex"} min-h-0 min-w-0 flex-col overflow-hidden`}
        >
          <div className="flex shrink-0 items-center gap-2 px-3 pt-2 lg:px-6">
            <MemberPicker detail={data} member={member} select={selectMember} />
            <Badge
              variant="secondary"
              className="shrink-0"
              title="正在工作的子 Agent 数量"
            >
              子 Agent · {working} 工作中
            </Badge>
            <CardDescription className="min-w-0 truncate text-xs">
              {current?.model ||
                state.models.find((m) => m.id === t.model_id)?.model}
            </CardDescription>
          </div>
          <Conversation key={member} detail={data} member={member} />
        </section>
        <aside
          aria-label="会话上下文"
          className={`${info ? "block" : "hidden"} ${hideContext ? "lg:hidden" : "lg:block"} min-h-0 min-w-0 border-l bg-card/50`}
        >
          <ScrollArea className="h-full [&_[data-slot=scroll-area-viewport]>div]:!block">
            <Execution state={state} data={data} member={member} />
          </ScrollArea>
        </aside>
      </div>
    </>
  );
}
const statuses = ["open", "fixed", "dismissed", "accepted", "withdrawn"].map(
  (v) => [v, labels[v]] as const,
);
type ProjectGroup = {
  id: number;
  name: string;
  findings: Finding[];
};

export function Findings({ pid, revision, refresh }: Live & { pid: number }) {
  const grouped = pid === 0;
  const groupsData = useData<ProjectGroup[]>(
    grouped ? "findings" : "",
    revision,
  ).data;
  const single = useData<Finding[]>(
    grouped ? "" : `projects/${pid}/findings`,
    revision,
  );
  const [filter, set] = useState("all");
  const [msg, report] = useState("");
  const [failure, fail] = useState("");
  const data = grouped ? undefined : single.data;
  const error = grouped ? undefined : single.error;
  const groups = (grouped ? (groupsData ?? []) : []).map((g) => ({
    ...g,
    findings: g.findings.filter((f) => filter === "all" || f.state === filter),
  }));
  const list = grouped
    ? []
    : (single.data ?? []).filter(
        (f) => filter === "all" || f.state === filter,
      );
  const paged = usePagination(list, 20, `${pid}:${filter}`);
  const projectCount = groups.length;
  if (grouped && projectCount === 0 && data)
    return <Empty>暂无项目或漏洞</Empty>;
  if (!grouped && !pid) return <Empty>请先创建项目</Empty>;
  if (grouped ? !data : !single.data) return <Loading error={error} />;
  async function save(items: unknown) {
    const r = await api<{ count: number }>(`projects/${pid}/findings`, items);
    report(`新增 ${r.count} 条，重复项已跳过`);
    refresh();
  }
  return (
    <Panel
      title="项目漏洞"
      action={
        <ItemActions className="flex-wrap">
          <Form
            title="导入报告"
            description="支持 JSON 数组或含 findings 数组的历史报告，最大 4 MiB。按标题、文件和行号去重。"
            submit="导入"
            trigger={
              <Button variant="outline">
                <Upload />
                导入报告
              </Button>
            }
            onSave={async (d) =>
              save(JSON.parse(await (d.get("report") as File).text()))
            }
          >
            <Field label="报告文件">
              <Input type="file" accept=".json" name="report" required />
            </Field>
          </Form>
          <Form
            title="登记漏洞"
            description="记录已确认的问题、受影响位置和修复建议。"
            onSave={async (d) =>
              save([{ ...Object.fromEntries(d), line: Number(d.get("line")) }])
            }
          >
            <Field label="标题">
              <Input name="title" required />
            </Field>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="等级">
                <Choice
                  label="等级"
                  name="severity"
                  defaultValue="medium"
                  options={["critical", "high", "medium", "low", "info"].map(
                    (v) => [v, labels[v]],
                  )}
                />
              </Field>
              <Field label="CWE">
                <Input name="cwe" />
              </Field>
              <Field label="路径">
                <Input name="path" />
              </Field>
              <Field label="行号">
                <Input name="line" type="number" min={0} />
              </Field>
            </div>
            <Field label="成因">
              <Textarea name="cause" required />
            </Field>
            <Field label="影响链路">
              <Textarea name="chain" required />
            </Field>
            <Field label="证据">
              <Textarea name="evidence" required />
            </Field>
            <Field label="影响">
              <Textarea name="impact" />
            </Field>
            <Field label="修复建议">
              <Textarea name="recommendation" />
            </Field>
          </Form>
        </ItemActions>
      }
    >
      <div className="flex flex-wrap items-center gap-3">
        <Choice
          label="漏洞状态"
          value={filter}
          onValueChange={set}
          options={[["all", "全部状态"], ...statuses]}
        />
        <CardDescription>
          {list.length} 条　{msg}
        </CardDescription>
      </div>
      {failure && <Failure>{failure}</Failure>}
      {grouped ? (
        groups.map(
          (g) =>
            g.findings.length > 0 && (
              <div key={g.id} className="mt-4 first:mt-0">
                <CardTitle className="mb-2 flex items-center gap-2">
                  {g.name}
                  <span className="text-sm font-normal text-muted-foreground">
                    {g.findings.length} 条
                  </span>
                </CardTitle>
                <FindingsTable
                  list={g.findings}
                  refresh={refresh}
                  fail={fail}
                  empty={false}
                />
              </div>
            ),
        )
      ) : (
        <FindingsTable
          list={paged.rows}
          refresh={refresh}
          fail={fail}
          empty={!list.length}
        />
      )}
      {!grouped && (
        <Pagination
          page={paged.page}
          pages={paged.pages}
          total={paged.total}
          pageSize={paged.pageSize}
          onPage={paged.setPage}
        />
      )}
    </Panel>
  );
}
function FindingsTable({
  list,
  refresh,
  fail,
  empty,
}: {
  list: Finding[];
  refresh: Refresh;
  fail: (msg: string) => void;
  empty: boolean;
}) {
  return (
    <Table>
      <TableHeader>
        <TableRow>
          {["编号", "等级", "漏洞标题", "位置", "CWE", "处理状态", "操作"].map(
            (title) => (
              <TableHead key={title}>{title}</TableHead>
            ),
          )}
        </TableRow>
      </TableHeader>
      <TableBody>
        {empty && (
          <TableRow>
            <TableCell
              colSpan={7}
              className="h-32 text-center text-muted-foreground"
            >
              没有符合条件的漏洞记录
            </TableCell>
          </TableRow>
        )}
        {list.map((f) => (
          <TableRow key={f.id}>
            <TableCell className="text-muted-foreground">#{f.id}</TableCell>
            <TableCell>
              <Status value={f.severity} />
            </TableCell>
            <TableCell className="max-w-sm min-w-44 font-medium whitespace-normal wrap-anywhere">
              {f.title}
            </TableCell>
            <TableCell className="max-w-md min-w-40 font-mono text-xs whitespace-normal wrap-anywhere">
              {f.path || "—"}
              {f.line ? `:${f.line}` : ""}
            </TableCell>
            <TableCell>{f.cwe || "—"}</TableCell>
            <TableCell>
              <Choice
                className="h-8! w-28"
                label="处理状态"
                value={f.state}
                options={statuses}
                onValueChange={async (value) => {
                  try {
                    fail("");
                    await api(`findings/${f.id}`, { state: value });
                    refresh();
                  } catch (err) {
                    fail(String(err));
                  }
                }}
              />
            </TableCell>
            <TableCell>
              <FindingDetail f={f} all={list} />
            </TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

function FindingDetail({ f, all }: { f: Finding; all: Finding[] }) {
  return (
    <Dialog>
      <DialogTrigger asChild>
        <Button variant="outline" size="sm">
          查看详情
        </Button>
      </DialogTrigger>
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-3xl">
        <DialogHeader>
          <DialogTitle className="wrap-anywhere">{f.title}</DialogTitle>
          <DialogDescription className="wrap-anywhere">
            {f.cwe} {f.path}
            {f.line ? `:${f.line}` : ""}
          </DialogDescription>
        </DialogHeader>
        <div className="flex items-center gap-2">
          <Status value={f.severity} />
          <Status value={f.state} />
        </div>
        <FieldDescription>
          {f.author_task
            ? `提交者：${f.author_member || "Agent"}（任务 #${f.author_task}）`
            : "人工登记或导入"}
          {f.review_decision ? ` · 审核裁决：${f.review_decision}` : ""}
          {f.source ? ` · 来源：${f.source}` : ""}
        </FieldDescription>
        {!!f.review_reason && (
          <FieldDescription>主模型审核：{f.review_reason}</FieldDescription>
        )}
        {!!f.withdrawn_reason && (
          <FieldDescription>撤回原因：{f.withdrawn_reason}</FieldDescription>
        )}
        {!!f.related_ids?.length && (
          <section className="grid min-w-0 gap-2">
            <CardTitle>组合链路</CardTitle>
            <div className="flex flex-wrap items-center gap-2">
              {f.related_ids.map((rid, i) => {
                const rel = all.find((x) => x.id === rid);
                return (
                  <span key={rid} className="flex items-center gap-2">
                    {i > 0 && <span aria-hidden>→</span>}
                    <span className="inline-flex items-center gap-1 rounded-md border px-2 py-1 text-xs">
                      <Status value={rel?.severity || "info"} />
                      <span className="font-medium">#{rid}</span>
                      <span className="max-w-56 truncate">
                        {rel ? rel.title : "（漏洞已删除）"}
                      </span>
                    </span>
                  </span>
                );
              })}
            </div>
            <FieldDescription>
              以上漏洞与本条组成组合利用链，按顺序串联评估整体影响。
            </FieldDescription>
          </section>
        )}
        {(
          [
            ["漏洞成因", f.cause || ""],
            ["影响链路", f.chain || ""],
            ["证据", f.evidence],
            ["影响", f.impact],
            ["修复建议", f.recommendation],
          ] as const
        ).map(
          ([label, text]) =>
            text && (
              <section className="grid min-w-0 gap-2" key={label}>
                <CardTitle>{label}</CardTitle>
                <ChatMarkdown text={text} />
              </section>
            ),
        )}
        {f.exploit && (
          <section className="grid min-w-0 gap-2">
            <CardTitle>PoC / EXP（Burp 发包）</CardTitle>
            <pre className="overflow-x-auto rounded-md bg-muted p-3 font-mono text-xs whitespace-pre wrap-anywhere">
              {f.exploit}
            </pre>
          </section>
        )}
      </DialogContent>
    </Dialog>
  );
}

function DreamSources({
  note,
  select,
  refresh,
}: {
  note: Note;
  select: (id: number) => void;
  refresh: Refresh;
}) {
  const [open, setOpen] = useState(false);
  const { data, error } = useData<Note[]>(open ? `dream/${note.id}` : "", 0);
  return (
    <Dialog open={open} onOpenChange={setOpen}>
      <DialogTrigger asChild>
        <Button size="sm" variant="outline">
          查看 {note.source_count} 条原文
        </Button>
      </DialogTrigger>
      <DialogContent className="max-h-[90dvh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{note.title}</DialogTitle>
          <DialogDescription>
            还原后，每条记忆将独立参与检索。
          </DialogDescription>
        </DialogHeader>
        {!data ? (
          <Loading error={error} />
        ) : (
          data.map((n) => (
            <Item key={n.id} variant="outline">
              <ItemContent className="wrap-anywhere">
                <ItemTitle>
                  #{n.id} · {time(n.created)}
                  {n.source && (
                    <Button
                      size="sm"
                      variant="link"
                      onClick={() => select(n.source!)}
                    >
                      任务 #{n.source}
                    </Button>
                  )}
                </ItemTitle>
                <ItemDescription className="line-clamp-none whitespace-pre-wrap">
                  {n.body}
                </ItemDescription>
              </ItemContent>
            </Item>
          ))
        )}
        <Action
          run={async () => {
            await api(`dream/${note.id}/undo`, {});
            setOpen(false);
            refresh();
          }}
        >
          撤销整理
        </Action>
      </DialogContent>
    </Dialog>
  );
}
export function Library({
  kind,
  revision,
  refresh,
  select,
}: Live & { kind: string; select: (id: number) => void }) {
  const [q, search] = useState("");
  const { data, error } = useData<Note[]>(
    `knowledge?kind=${kind}&q=${encodeURIComponent(q)}`,
    revision,
  );
  return (
    <Panel
      title={`全局${labels[kind]}`}
      action={
        <Form
          title={"新建" + labels[kind]}
          description="手动录入直接启用，所有项目都可推荐。请勿录入凭据和项目私有信息。"
          onSave={async (d) => {
            await api("knowledge", { ...Object.fromEntries(d), kind });
            search("");
            refresh();
          }}
        >
          <Field label="名称">
            <Input name="title" required />
          </Field>
          <Field label="正文">
            <Textarea
              name="body"
              required
              rows={7}
              placeholder={
                kind === "skill"
                  ? "适用场景、步骤、验收标准"
                  : "希望团队长期记住的工程约定"
              }
            />
          </Field>
        </Form>
      }
    >
      <form
        className="flex gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          search(String(new FormData(e.currentTarget).get("q")));
        }}
      >
        <Input
          aria-label="知识检索"
          name="q"
          placeholder="输入代码标识符、中文关键词，按 BM25 推荐"
          onChange={(e) => {
            if (!e.target.value) search("");
          }}
        />
        <Button variant="outline">
          <Search />
          推荐
        </Button>
      </form>
      <FieldDescription>
        {kind === "memory"
          ? "记忆直接写入工作目录并参与推荐。请核实来源，发现错误可随时修改或删除。"
          : "技能直接生效并跨项目推荐，可随时归档或删除。"}
        {q && "当前仅搜索已启用内容。"}
      </FieldDescription>
      {!data ? (
        <Loading error={error} />
      ) : !data.length ? (
        <Empty>暂无{q ? "匹配项" : labels[kind]}</Empty>
      ) : (
        data.map((n) => (
          <Card key={n.id} className="wrap-anywhere">
            <CardHeader>
              <CardTitle className="flex flex-wrap items-center gap-2">
                <Status value={n.state} />
                {!!n.source_count && (
                  <Badge variant="outline">
                    Dream · {n.automatic ? "自动" : "手动"}
                  </Badge>
                )}
                {n.title}
              </CardTitle>
              <CardDescription>
                {n.score !== undefined
                  ? `BM25 ${n.score.toPrecision(3)}`
                  : time(n.created)}
              </CardDescription>
            </CardHeader>
            <CardContent className="text-sm whitespace-pre-wrap">
              {n.body}
            </CardContent>
            <CardFooter className="flex-wrap justify-end gap-2">
              {n.source && (
                <Button
                  variant="link"
                  size="sm"
                  className="mr-auto"
                  onClick={() => select(n.source!)}
                >
                  来源任务 #{n.source}
                </Button>
              )}
              {n.source_count ? (
                <DreamSources note={n} select={select} refresh={refresh} />
              ) : (
                ["active", "archived"]
                  .filter((v) => v !== n.state)
                  .map((v) => (
                    <Action
                      key={v}
                      run={async () => {
                        await api(`knowledge/${n.id}`, { state: v });
                        refresh();
                      }}
                    >
                      {v === "active" ? "恢复启用" : "归档"}
                    </Action>
                  ))
              )}
            </CardFooter>
          </Card>
        ))
      )}
    </Panel>
  );
}
