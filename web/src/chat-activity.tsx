import { useState, type ReactNode } from "react";
import {
  ChevronRight,
  FileText,
  Terminal,
  Search,
  MessageSquare,
  Users,
  BookOpen,
  CircleAlert,
  CircleCheck,
  ListFilter,
  Sparkles,
  type LucideIcon,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "@/components/ui/collapsible";
import { Spinner } from "@/components/ui/spinner";
import { ChatMarkdown, CodeOutput } from "./chat-markdown";

export type Call = {
  call_id: string;
  tool: string;
  arguments: string;
  result: string;
  finished: number;
  more_text?: number;
};
type Fields = Record<string, unknown>;
function parse(s: string): Fields {
  try {
    const v = JSON.parse(s);
    if (v && typeof v === "object" && !Array.isArray(v)) return v;
  } catch {
    /* The list API only supplies a preview for long results. */
  }
  return {};
}
function pretty(s: string) {
  try {
    return JSON.stringify(JSON.parse(s), null, 2);
  } catch {
    return s;
  }
}
function str(v: unknown) {
  return typeof v === "string" ? v : "";
}
const operations: Record<string, [LucideIcon, string]> = {
  read: [FileText, "读取"],
  read_buffer: [ListFilter, "读取缓冲区"],
  python: [Terminal, "运行 Python"],
  use_python_tool: [Terminal, "调用自建工具"],
  save_python: [Terminal, "保存工具"],
  list_python_tools: [Search, "查找工具"],
  delete_python_tool: [Terminal, "删除工具"],
  read_forum: [MessageSquare, "查看项目论坛"],
  search_forum: [Search, "搜索论坛"],
  post_forum: [MessageSquare, "发布主题"],
  reply_forum: [MessageSquare, "回复讨论"],
  pin_forum: [MessageSquare, "调整置顶"],
  delete_forum: [MessageSquare, "删除帖子"],
  forum_members: [Users, "查看项目成员"],
  subscribe_forum: [MessageSquare, "更新订阅"],
  spawn_agent: [Users, "分派子任务"],
  wait: [Users, "等待子任务"],
  memory: [BookOpen, "工作记忆"],
  recall: [Search, "检索知识"],
  remember: [BookOpen, "保存记忆"],
  learn_skill: [BookOpen, "保存技能"],
  submit_review: [CircleCheck, "提交审查"],
  submit_finding: [CircleCheck, "提交漏洞"],
  withdraw_finding: [CircleAlert, "撤回漏洞"],
  list_findings: [BookOpen, "查看漏洞列表"],
  reply_user: [MessageSquare, "回复消息"],
};
function callLabel(tool: string, a: Fields) {
  const [icon, label] = operations[tool] || [Terminal, tool];
  const paths = Array.isArray(a.paths)
    ? a.paths.filter((p) => typeof p === "string")
    : [];
  const path = str(a.path) || paths.join("、");
  const detail =
    tool === "python"
      ? str(a.code)
          .split("\n")
          .find((s) => s.trim() && !/^\s*(import |from |#)/.test(s))
          ?.trim() || str(a.code).split("\n")[0]
      : tool === "read_buffer"
        ? str(a.query) || `从字节 ${a.offset || 0} 开始`
        : path ||
          str(a.query) ||
          str(a.title) ||
          str(a.focus) ||
          str(a.name) ||
          str(a.action) ||
          (a.tool_id ? `#${a.tool_id}` : "");
  return {
    icon,
    label:
      tool === "read" && paths.length > 1
        ? `读取 ${paths.length} 个文件`
        : tool === "read_buffer" && a.query
          ? "搜索缓冲区"
          : label,
    detail: detail.slice(0, 160),
  };
}

type FoldProps = {
  title: string;
  hint?: string;
  meta?: string;
  icon?: LucideIcon;
  busy?: boolean;
  error?: boolean;
  onExpand?: () => void;
  children: ReactNode;
};
export function ActivityFold({
  title,
  hint,
  meta,
  icon: Icon,
  busy,
  error,
  onExpand,
  children,
}: FoldProps) {
  const [open, set] = useState(false);
  return (
    <Collapsible
      open={open}
      onOpenChange={(v) => {
        set(v);
        if (v) onExpand?.();
      }}
      className="min-w-0"
    >
      <CollapsibleTrigger asChild>
        <Button
          variant="ghost"
          className="group/activity -ml-1.5 flex h-auto min-h-7 max-w-full justify-start gap-2 px-1.5 py-1 text-[13px] font-normal text-muted-foreground hover:bg-muted/60 hover:text-foreground"
          title={[title, hint, meta].filter(Boolean).join(" · ")}
        >
          {busy ? (
            <Spinner className="size-3.5" />
          ) : error ? (
            <CircleAlert className="size-3.5 text-destructive" />
          ) : Icon ? (
            <Icon className="size-3.5 opacity-75" />
          ) : null}
          <span className={error ? "shrink-0 text-destructive" : "shrink-0"}>
            {title}
          </span>
          {hint && (
            <span className="min-w-0 truncate text-left font-mono text-xs opacity-85">
              {hint}
            </span>
          )}
          {meta && (
            <span className="hidden shrink-0 text-xs opacity-70 sm:inline">
              {meta}
            </span>
          )}
          <ChevronRight className="size-3.5 shrink-0 opacity-65 transition-transform group-data-[state=open]/activity:rotate-90" />
        </Button>
      </CollapsibleTrigger>
      <CollapsibleContent className="ml-1.5 min-w-0 py-1.5 pl-3.5 border-l border-border/80 sm:pl-5">
        {children}
      </CollapsibleContent>
    </Collapsible>
  );
}
export function Thought({
  text,
  pending,
  load,
}: {
  text: string;
  pending: boolean;
  load: () => void;
}) {
  const first = text
    .trim()
    .split("\n", 1)[0]
    .replace(/^[#*\s]+|[*\s]+$/g, "");
  return (
    <ActivityFold
      title={pending ? "正在思考" : "思考过程"}
      icon={Sparkles}
      busy={pending}
      hint={first.length < 65 && first !== text.trim() ? first : undefined}
      onExpand={load}
    >
      <div className="max-h-96 overflow-auto pr-3 text-[14px] leading-7 text-muted-foreground">
        <ChatMarkdown text={text} />
      </div>
    </ActivityFold>
  );
}
function CallDetails({
  c,
  args,
  result,
}: {
  c: Call;
  args: Fields;
  result: Fields;
}) {
  const files = Array.isArray(result.files) ? (result.files as Fields[]) : [];
  const output = str(result.output) || str(result.content);
  return (
    <div className="grid min-w-0 grid-cols-1 gap-2">
      {c.tool === "python" && typeof args.code === "string" ? (
        <>
          <CodeOutput title="Python" text={args.code} />
          {(args.args !== undefined || args.timeout !== undefined) && (
            <CodeOutput
              title="运行参数"
              text={JSON.stringify(
                { args: args.args, timeout: args.timeout },
                null,
                2,
              )}
            />
          )}
        </>
      ) : (
        c.arguments &&
        c.arguments !== "{}" && (
          <CodeOutput title="参数" text={pretty(c.arguments)} />
        )
      )}
      {files.length > 0 ? (
        files.map((f, i) => (
          <CodeOutput
            key={i}
            title={str(f.path) || `文件 ${i + 1}`}
            text={
              [
                str(f.error) || str(f.content),
                f.next_path ? `续读：${f.next_path}` : "",
              ]
                .filter(Boolean)
                .join("\n") || "空文件"
            }
          />
        ))
      ) : output ? (
        <CodeOutput
          title={
            typeof result.exit_code === "number"
              ? `输出 · 退出码 ${result.exit_code}`
              : "输出"
          }
          text={output}
        />
      ) : (
        <CodeOutput title="结果" text={pretty(c.result) || "等待结果…"} />
      )}
      {(files.length > 0 || output || typeof args.code === "string") && (
        <ActivityFold title="原始调用数据">
          <div className="grid gap-2">
            <CodeOutput title="参数" text={pretty(c.arguments)} />
            <CodeOutput title="结果" text={pretty(c.result)} />
          </div>
        </ActivityFold>
      )}
      <span className="text-xs wrap-anywhere text-muted-foreground">
        {c.tool} · {c.call_id}
        {result.truncated ? " · 输出已截断" : ""}
        {result.buffer_id ? " · 长结果已缓存" : ""}
      </span>
    </div>
  );
}
export function ToolActivity({
  call,
  interrupted,
  load,
}: {
  call: Call;
  interrupted: boolean;
  load: () => void;
}) {
  const args = parse(call.arguments),
    result = parse(call.result);
  const { label, icon, detail } = callLabel(call.tool, args);
  const failed =
    !!result.error ||
    !!result.timeout ||
    (typeof result.exit_code === "number" && result.exit_code !== 0) ||
    (Array.isArray(result.files) && result.files.some((f) => f.error));
  const pending = !call.finished && !interrupted;
  const suffix = failed
    ? result.timeout
      ? " · 超时"
      : " · 失败"
    : !call.finished && interrupted
      ? " · 已中断"
      : "";
  const elapsed =
    typeof result.elapsed_ms === "number"
      ? result.elapsed_ms < 1000
        ? `${result.elapsed_ms} ms`
        : `${(result.elapsed_ms / 1000).toFixed(1)} s`
      : undefined;
  const report =
    call.tool === "submit_review" &&
    !!call.finished &&
    result.ok === true &&
    result.submitted !== false &&
    str(args.body);
  return (
    <>
      {report && (
        <div
          className="my-3 grid min-w-0 grid-cols-1 gap-2 border-l-2 border-primary pl-4"
          aria-label="已提交审查报告"
        >
          <span className="text-xs text-primary">
            审查报告已提交
            {typeof result.id === "number" && ` · 帖子 #${result.id}`}
          </span>
          <h3 className="font-semibold wrap-anywhere">{str(args.title)}</h3>
          <ChatMarkdown text={report} />
        </div>
      )}
      <ActivityFold
        title={result.submitted === false ? "暂未提交" : label + suffix}
        hint={report ? "" : detail}
        meta={elapsed}
        icon={icon}
        busy={pending}
        error={failed}
        onExpand={load}
      >
        <CallDetails c={call} args={args} result={result} />
      </ActivityFold>
    </>
  );
}
