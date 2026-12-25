import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { MessageSquare, ArrowDown, ArrowUp, Pause, Play } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { Input } from "@/components/ui/input";
import { Checkbox } from "@/components/ui/checkbox";
import { Field as FormField, FieldLabel } from "@/components/ui/field";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Thought, ToolActivity, type Call } from "./chat-activity";
import { ChatMarkdown, CopyText } from "./chat-markdown";
import { Spinner } from "@/components/ui/spinner";
import { ScrollArea } from "@/components/ui/scroll-area";
import { api, labels, time, type Detail, type Model, type Task } from "./api";
import {
  Action,
  Choice,
  Empty,
  Failure,
  Field,
  Form,
  Loading,
  Status,
  useData,
  type Refresh,
} from "./common";

type Turn = {
  id: number;
  member: number;
  round: number;
  part: number;
  state: string;
  content: string;
  reasoning: string;
  truncated: number;
  failure?: string;
  compression?: string;
  more_text: number;
  created: number;
  calls: Call[];
};
type Message = {
  id: number;
  body: string;
  state: string;
  answer: string;
  created: number;
  answered?: number;
};
type ChatEvent = { id: string; time: number } & (
  | { turn: Turn }
  | { message: Message }
  | { answer: string }
  | { interruptions: number; recovered: boolean; failure?: string }
);
// Server timestamps have second precision. Place a reply at its matching tool,
// not after all later turns that happened within that same second.
function conversationEvents(turns: Turn[], messages: Message[]) {
  const events: ChatEvent[] = messages
    .map((message) => ({
      id: `m${message.id}`,
      time: message.created,
      message,
    }))
    .reverse();
  const answers = new Map(
    messages.filter((m) => m.answer).map((m) => [m.id, m]),
  );
  let interruption: Extract<ChatEvent, { interruptions: number }> | undefined;
  for (let i = turns.length - 1; i >= 0; i--) {
    const turn = turns[i];
    if (
      turn.state === "interrupted" &&
      !turn.compression &&
      !turn.content &&
      !turn.reasoning &&
      !turn.calls.length
    ) {
      if (!interruption || interruption.failure !== turn.failure) {
        interruption = {
          id: `i${turn.id}`,
          time: turn.created,
          interruptions: 0,
          failure: turn.failure,
          recovered: false,
        };
        events.push(interruption);
      }
      interruption.interruptions++;
      continue;
    }
    if (interruption && turn.state === "completed")
      interruption.recovered = true;
    interruption = undefined;
    events.push({ id: `t${turn.id}`, time: turn.created, turn });
    for (const call of turn.calls) {
      if (call.tool !== "reply_user" || !call.finished) continue;
      try {
        const m = answers.get(JSON.parse(call.result).answered);
        if (m) {
          events.push({
            id: `a${m.id}`,
            time: Math.max(m.created, turn.created),
            answer: m.answer,
          });
          answers.delete(m.id);
        }
      } catch {
        /* Older sessions may have incomplete call metadata. */
      }
    }
  }
  for (const m of answers.values())
    events.push({
      id: `a${m.id}`,
      time: m.answered || m.created,
      answer: m.answer,
    });
  return events.sort((a, b) => a.time - b.time);
}

function TurnView({
  task,
  turn,
  name,
}: {
  task: number;
  turn: Turn;
  name: string;
}) {
  const [full, setFull] = useState<Turn>(),
    [error, fail] = useState(""),
    [loading, wait] = useState(false);
  const v = full?.state === turn.state ? full : turn;
  const active = ["generating", "ready", "executing"].includes(turn.state);
  const interrupted = v.state === "interrupted";
  const meta = `${name} · ${v.part ? "" : "汇总 · "}第 ${v.round} 轮 · ${time(v.created)}`;
  async function load() {
    if (
      loading ||
      v === full ||
      (!turn.more_text && !turn.calls.some((c) => c.more_text))
    )
      return;
    wait(true);
    try {
      const result = await api<Turn>(`tasks/${task}/turns/${turn.id}`);
      setFull(result);
    } catch (e) {
      fail(String(e));
    } finally {
      wait(false);
    }
  }
  useEffect(() => {
    if (active && full) setFull(undefined);
  }, [turn]);
  return (
    <article aria-label={meta} className="group/turn min-w-0">
      {v.compression && (
        <div className="my-4 flex items-center gap-3 text-xs text-muted-foreground before:h-px before:flex-1 before:bg-border after:h-px after:flex-1 after:bg-border">
          上下文已压缩 · {v.compression} · 第 {v.round} 轮
        </div>
      )}
      {v.reasoning && (
        <Thought
          text={v.reasoning}
          pending={v.state === "generating" && !v.content}
          load={load}
        />
      )}
      {v.content && (
        <div className="my-2.5">
          <ChatMarkdown text={v.content} />
        </div>
      )}
      {v.calls.map((c) => (
        <ToolActivity
          key={c.call_id}
          call={c}
          interrupted={interrupted}
          load={load}
        />
      ))}
      {active && !v.reasoning && !v.content && !v.calls.length && (
        <div className="flex items-center gap-2 py-1 text-sm text-muted-foreground">
          <Spinner className="size-3.5" />
          正在处理…
        </div>
      )}
      {interrupted && (
        <p className="py-1 text-xs text-muted-foreground">
          第 {v.round} 轮未完成 · {v.failure || "未记录具体原因"} ·{" "}
          {time(v.created)}
        </p>
      )}
      {v.truncated ? (
        <p className="text-xs text-muted-foreground">此轮记录已达到保留上限</p>
      ) : null}
      {(v.more_text || v.calls.some((c) => c.more_text)) && v !== full && (
        <Button
          variant="link"
          size="sm"
          className="px-0"
          disabled={loading}
          onClick={load}
        >
          {loading ? "载入中…" : "载入完整回合"}
        </Button>
      )}
      {v.content && (
        <div className="flex items-center gap-2 text-xs text-muted-foreground transition-opacity sm:opacity-0 sm:group-hover/turn:opacity-100 sm:group-focus-within/turn:opacity-100">
          <CopyText text={v.content} label="复制回答" />
          {meta}
        </div>
      )}
      {error && <Failure>{error}</Failure>}
    </article>
  );
}
export function ContinueTask({
  task,
  refresh,
}: {
  task: Pick<Task, "id" | "minutes" | "tokens" | "used" | "infinite" | "model_id"> & {
    state?: string;
  };
  refresh: Refresh;
}) {
  const { data } = useData<{ models: Model[] }>("state", 0, 0);
  const models = (data?.models || []).filter(
    (m: Model) => m.id !== task.model_id,
  );
  return (
    <Form
      title="继续运行"
      description={
        task.state === "completed"
          ? "旧任务已结束，原上下文已释放。将重新读取目录清单，参考上次报告继续，保留历史和累计 Token，0 表示不限。"
          : task.infinite
            ? "从已保存边界继续，已完成工具不会重复执行。原客户端须在线。可保持原模型或切换到其他已配置模型继续；无限模式下提交报告后持续审查，0 表示不限。"
            : "从已保存边界继续，已完成工具不会重复执行。原客户端须在线。可保持原模型或切换到其他已配置模型继续；普通模式下模型提交报告或最终总结后任务结束，0 表示不限。"
      }
      submit="继续运行"
      trigger={
        <Button variant="outline" size="sm">
          <Play />
          继续运行
        </Button>
      }
      onSave={async (d) => {
        const model = Number(d.get("model") || 0);
        await api(`tasks/${task.id}/resume`, {
          minutes: Number(d.get("minutes")),
          tokens: Number(d.get("tokens")),
          infinite: d.has("infinite"),
          ...(model > 0 ? { model } : {}),
        });
        refresh();
      }}
    >
      <Field label="本次分钟上限">
        <Input
          name="minutes"
          type="number"
          min={0}
          max={1440}
          required
          defaultValue={task.minutes}
        />
      </Field>
      <Field label={`累计 Token 上限 · 已用 ${task.used}`}>
        <Input
          name="tokens"
          type="number"
          min={0}
          max={1000000000}
          required
          defaultValue={task.tokens}
        />
      </Field>
      <Field label="切换模型（可选）">
        <Choice
          name="model"
          label="切换模型"
          placeholder="保持原模型"
          className="min-w-0 w-full"
          options={models.map((m: Model) => [
            String(m.id),
            `${m.name} · ${m.model}`,
            !m.ready,
          ])}
        />
      </Field>
      <FormField orientation="horizontal">
        <Checkbox
          name="infinite"
          id={`infinite-${task.id}`}
          defaultChecked={!!task.infinite}
        />
        <FieldLabel htmlFor={`infinite-${task.id}`}>
          无限模式（持续审计直到预算耗尽或人工停止）
        </FieldLabel>
      </FormField>
    </Form>
  );
}
export const agentName = (member: number) =>
  member === 0 ? "主 Agent" : `子 Agent ${String(member).padStart(2, "0")}`;
export function MemberPicker({
  detail,
  member,
  select,
}: {
  detail: Detail;
  member: number;
  select: (member: number) => void;
}) {
  const t = detail.task[0];
  const members: Detail["members"] = detail.members.length
    ? detail.members
    : [{ name: "主 Agent", state: t.state, completed: 0 }];
  return (
    <Choice
      label="选择 Agent"
      className="h-8! min-w-0 max-w-[60%] shrink border-0 bg-transparent px-1.5 font-medium shadow-none hover:bg-muted dark:bg-transparent [&_[data-slot=select-value]]:truncate"
      value={String(member)}
      onValueChange={(v) => select(Number(v))}
      options={members.map((m) => [
        String(m.name === "主 Agent" ? 0 : Number(m.name.match(/\d+$/)?.[0])),
        `${m.nickname ? `${m.nickname} · ${m.name}` : m.name} · ${labels[m.state] || m.state}`,
      ])}
    />
  );
}

export function Conversation({
  detail,
  member,
}: {
  detail: Detail;
  member: number;
}) {
  const t = detail.task[0],
    task = t.id,
    name = agentName(member);
  const selected = detail.members.find((m) => m.name === name);
  const [revision, refresh] = useState(0),
    [pages, page] = useState<number[]>([]),
    [message, type] = useState(""),
    [sending, wait] = useState(false),
    [error, fail] = useState(""),
    [above, setAbove] = useState(false);
  const content = useRef<HTMLDivElement>(null);
  const follow = useRef(true);
  const ended = t.state === "completed" || selected?.state === "completed";
  const before = pages.at(-1) || 0;
  const { data, error: historyError } = useData<{
    turns: Turn[];
    messages: Message[];
    more: boolean;
  }>(
    `tasks/${task}/conversation?member=${member}&before=${before}`,
    revision,
    !before && !ended ? 1500 : 0,
  );
  function bottom() {
    const viewport = content.current?.closest<HTMLElement>(
      '[data-slot="scroll-area-viewport"]',
    );
    if (viewport) viewport.scrollTop = viewport.scrollHeight;
    follow.current = true;
    setAbove(false);
  }
  useLayoutEffect(() => {
    const viewport = content.current?.closest<HTMLElement>(
      '[data-slot="scroll-area-viewport"]',
    );
    if (!viewport) return;
    const scroll = () => {
      follow.current =
        viewport.scrollHeight - viewport.scrollTop - viewport.clientHeight < 56;
      setAbove(!follow.current);
    };
    viewport.scrollTop = before ? 0 : viewport.scrollHeight;
    scroll();
    viewport.addEventListener("scroll", scroll, { passive: true });
    return () => viewport.removeEventListener("scroll", scroll);
  }, [before, !!data]);
  useEffect(() => {
    if (data && !before && follow.current) bottom();
  }, [data, before]);
  const events = conversationEvents(
    data?.turns || [],
    before ? [] : data?.messages || [],
  );
  return (
    <div className="relative flex min-h-0 min-w-0 flex-1 flex-col">
      {historyError && <Failure>{historyError}</Failure>}
      <ScrollArea className="min-h-0 flex-1 [&_[data-slot=scroll-area-viewport]>div]:!block">
        <div
          ref={content}
          className="grid w-full min-w-0 grid-cols-1 gap-3 px-4 pt-5 pb-10 text-[15px] leading-7 sm:px-6 sm:pt-6"
        >
          {!data && !historyError && <Loading />}
          {(data?.more || pages.length > 0) && (
            <div className="flex justify-center gap-2">
              <Button
                size="sm"
                variant="outline"
                disabled={!data?.more}
                onClick={() => page([...pages, data!.turns.at(-1)!.id])}
              >
                更早回合
              </Button>
              {pages.length > 0 && (
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => page(pages.slice(0, -1))}
                >
                  较新回合
                </Button>
              )}
            </div>
          )}
          {data && !events.length && !historyError && (
            <Empty>
              {ended
                ? "此成员没有已保存的对话。"
                : `暂无对话记录，可以先给${name}留言。`}
            </Empty>
          )}
          {events.map((e) =>
            "interruptions" in e ? (
              <p key={e.id} className="text-xs text-muted-foreground">
                {e.interruptions} 次请求中断{e.failure && ` · ${e.failure}`}
                {e.recovered ? "，已恢复" : ""} · {time(e.time)}
              </p>
            ) : "turn" in e ? (
              <TurnView key={e.id} task={task} turn={e.turn} name={name} />
            ) : "answer" in e ? (
              <div key={e.id} className="group/answer my-2 grid min-w-0 gap-1">
                <ChatMarkdown text={e.answer} />
                <div className="flex items-center gap-2 text-xs text-muted-foreground sm:opacity-0 sm:group-hover/answer:opacity-100 sm:group-focus-within/answer:opacity-100">
                  <CopyText text={e.answer} label="复制回复" />
                  {time(e.time)}
                </div>
              </div>
            ) : (
              <div
                key={e.id}
                className="my-3 ml-auto grid min-w-0 max-w-[88%] justify-items-end gap-1.5"
              >
                <p className="max-w-full bg-muted px-4 py-2.5 whitespace-pre-wrap wrap-anywhere">
                  {e.message.body}
                </p>
                <span className="text-xs text-muted-foreground">
                  {time(e.time)} ·{" "}
                  {(
                    {
                      pending: "等待处理",
                      delivered: "已送达",
                      answered: "已回复",
                    } as Record<string, string>
                  )[e.message.state] || e.message.state}
                </span>
              </div>
            ),
          )}
        </div>
      </ScrollArea>
      {(above || before > 0) && (
        <Button
          type="button"
          variant="outline"
          size="sm"
          className={`absolute ${ended ? "bottom-16" : "bottom-36"} left-1/2 -translate-x-1/2 shadow-sm`}
          onClick={() => {
            page([]);
            bottom();
          }}
        >
          <ArrowDown />
          回到最新
        </Button>
      )}
      {ended ? (
        <div className="w-full px-6 py-4 text-center text-xs text-muted-foreground">
          此成员已结束 · 对话只读
        </div>
      ) : (
        <form
          className="w-full shrink-0 px-3 pb-3 sm:px-6 sm:pb-5"
          onSubmit={async (e) => {
            e.preventDefault();
            wait(true);
            fail("");
            try {
              await api(`tasks/${task}/messages`, { member, body: message });
              type("");
              page([]);
              bottom();
              refresh((v) => v + 1);
            } catch (e) {
              fail(String(e));
            } finally {
              wait(false);
            }
          }}
        >
          <div className="grid min-w-0 grid-cols-1 gap-2 border border-input bg-card p-2.5 shadow-sm transition-colors focus-within:border-foreground/45 sm:p-3">
            <Textarea
              aria-label="给 Agent 的消息"
              disabled={sending}
              className="max-h-40 min-h-12 resize-none border-0 bg-transparent px-1 py-1 text-[15px] leading-6 shadow-none focus-visible:ring-0 md:text-[15px] dark:bg-transparent"
              onKeyDown={(e) => {
                if (
                  e.key === "Enter" &&
                  !e.shiftKey &&
                  !e.nativeEvent.isComposing
                ) {
                  e.preventDefault();
                  if (message.trim() && !sending)
                    e.currentTarget.form?.requestSubmit();
                }
              }}
              maxLength={12000}
              rows={2}
              value={message}
              onChange={(e) => type(e.target.value)}
              placeholder={`给${name}发消息，补充要求或追问…`}
            />
            <div className="flex min-w-0 items-center justify-between gap-3 pl-1">
              <span className="truncate text-xs text-muted-foreground">
                {t.state === "running"
                  ? `${selected?.model || name} · Enter 发送，Shift + Enter 换行`
                  : "继续运行后处理留言"}
              </span>
              <Button
                type="submit"
                size="icon-sm"
                aria-label="发送"
                title="发送"
                className="bg-foreground text-background hover:bg-foreground/85"
                disabled={sending || !message.trim()}
              >
                {sending ? <Spinner /> : <ArrowUp />}
              </Button>
            </div>
          </div>
          {error && <Failure>{error}</Failure>}
        </form>
      )}
    </div>
  );
}
function ChatBody({ task, initial }: { task: number; initial: number }) {
  const [member, select] = useState(initial),
    [revision, bump] = useState(0);
  const refresh = () => bump((v) => v + 1);
  const { data, error } = useData<Detail>(`tasks/${task}`, revision, 2000);
  if (!data) return <Loading error={error} />;
  const t = data.task[0];
  return (
    <>
      <div className="flex flex-wrap items-center gap-2">
        <MemberPicker detail={data} member={member} select={select} />
        <Status value={t.state} />
        {t.state === "running" && (
          <Action
            run={async () => {
              await api(`tasks/${task}/pause`, {});
              refresh();
            }}
          >
            <Pause />
            暂停
          </Action>
        )}
        {!["running", "queued"].includes(t.state) &&
          (t.state !== "completed" || !!t.session_hash) && (
            <ContinueTask task={t} refresh={refresh} />
          )}
      </div>
      <Conversation key={member} detail={data} member={member} />
    </>
  );
}
export function AgentChat({
  task,
  member = 0,
  label = "Agent 对话",
}: {
  task: number;
  member?: number;
  label?: string;
}) {
  const [open, toggle] = useState(false);
  return (
    <Dialog open={open} onOpenChange={toggle}>
      <DialogTrigger asChild>
        <Button variant="outline" size="sm">
          <MessageSquare />
          {label}
        </Button>
      </DialogTrigger>
      <DialogContent className="flex h-[90dvh] min-h-0 flex-col overflow-hidden sm:max-w-5xl">
        <DialogHeader>
          <DialogTitle>任务 #{task} · Agent 对话</DialogTitle>
          <DialogDescription>成员交流与执行记录</DialogDescription>
        </DialogHeader>
        {open && <ChatBody task={task} initial={member} />}
      </DialogContent>
    </Dialog>
  );
}
