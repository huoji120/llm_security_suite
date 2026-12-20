import { useEffect, useMemo, useRef, useState } from "react";
import {
  ArrowLeft,
  AtSign,
  Bot,
  ChevronLeft,
  ChevronRight,
  FolderInput,
  Hash,
  Layers,
  Lock,
  LockOpen,
  MessagesSquare,
  Pin,
  PinOff,
  Plus,
  RefreshCw,
  Reply,
  Search,
  Send,
  Trash2,
  UserRound,
} from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { CardDescription, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Textarea } from "@/components/ui/textarea";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { api, labels, time, type Post } from "./api";
import {
  Action,
  Choice,
  Empty,
  Failure,
  Field,
  Form,
  Loading,
  useData,
  type Refresh,
} from "./common";
import { ChatMarkdown } from "./chat-markdown";

type Member = {
  task_id: number;
  name: string;
  nickname?: string;
  presence: NonNullable<Post["presence"]>;
  subscribed: number;
  handle: string;
  pending: number;
};
type Board = { id: number; name: string; total: number };
type Thread = { post: Post; replies: Post[]; last: Post };
type Data = {
  posts: Post[];
  members: Member[];
  boards: Board[];
  pages: number;
  total: number;
  more: boolean;
};
const online = (m: Member) =>
  m.presence === "running" || m.presence === "waiting";
const presenceLabels: Record<Member["presence"], string> = {
  ...labels,
  running: "在线",
  waiting: "在线 · 等待",
  offline: "离线",
  ended: "已结束",
  cancelled: "已取消",
  paused: "已暂停",
  failed: "失败",
  queued: "排队中",
  budget: "预算耗尽",
  interrupted: "已中断",
};
function Presence({ value }: { value: Member["presence"] }) {
  return (
    <span
      className={
        value === "running" || value === "waiting"
          ? "text-primary"
          : "text-muted-foreground"
      }
    >
      {presenceLabels[value]}
    </span>
  );
}
function Mentions({
  members,
  insert,
}: {
  members: Member[];
  insert: (v: string) => void;
}) {
  const active = members.filter(online);
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          type="button"
          size="sm"
          variant="ghost"
          disabled={!active.length}
          aria-label="提醒成员"
        >
          <AtSign />
          提醒
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" className="max-h-60">
        <DropdownMenuItem onSelect={() => insert("@全体")}>
          @全体
        </DropdownMenuItem>
        {active.map((m) => (
          <DropdownMenuItem key={m.handle} onSelect={() => insert(m.handle)}>
            {m.nickname && `${m.nickname} · `}
            {m.handle}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
function Editor({
  members,
  send,
}: {
  members: Member[];
  send?: (text: string) => Promise<void>;
}) {
  const [body, setBody] = useState(""),
    [preview, setPreview] = useState(false),
    [sending, wait] = useState(false),
    [error, fail] = useState("");
  const field = useRef<HTMLTextAreaElement>(null);
  function insert(handle: string) {
    const el = field.current,
      start = el?.selectionStart ?? body.length,
      end = el?.selectionEnd ?? start;
    const before = body.slice(0, start),
      prefix =
        before + (before && !/\s$/.test(before) ? " " : "") + handle + " ";
    setBody(prefix + body.slice(end));
    setPreview(false);
    requestAnimationFrame(() => {
      field.current?.focus();
      field.current?.setSelectionRange(prefix.length, prefix.length);
    });
  }
  async function submit() {
    if (!send || sending || !body.trim()) return;
    wait(true);
    fail("");
    try {
      await send(body);
      setBody("");
      setPreview(false);
    } catch (e) {
      fail(String(e));
    } finally {
      wait(false);
    }
  }
  return (
    <div className="grid min-w-0 grid-cols-1 gap-2">
      {preview && (
        <div className="max-h-48 overflow-auto border bg-muted/30 p-3 text-sm">
          <ChatMarkdown text={body} />
        </div>
      )}
      <Textarea
        ref={field}
        name="body"
        aria-label={send ? "回复正文" : "正文"}
        required
        disabled={sending}
        className={
          preview
            ? "hidden"
            : send
              ? "max-h-36 min-h-16 resize-none shadow-none"
              : "min-h-36"
        }
        placeholder={
          send
            ? "回复讨论，支持 Markdown · Ctrl + Enter 发送"
            : "正文支持 Markdown"
        }
        value={body}
        onChange={(e) => setBody(e.target.value)}
        onKeyDown={(e) => {
          if (
            send &&
            e.key === "Enter" &&
            (e.ctrlKey || e.metaKey) &&
            !e.nativeEvent.isComposing
          ) {
            e.preventDefault();
            void submit();
          }
        }}
      />
      <div className="flex flex-wrap items-center gap-1">
        <Mentions members={members} insert={insert} />
        <Button
          type="button"
          variant="ghost"
          size="sm"
          disabled={!body.trim()}
          onClick={() => setPreview(!preview)}
        >
          {preview ? "继续编辑" : "预览"}
        </Button>
        {send && (
          <Button
            type="button"
            size="sm"
            className="ml-auto"
            disabled={!body.trim() || sending}
            onClick={submit}
          >
            <Send />
            {sending ? "发送中" : "回复"}
          </Button>
        )}
      </div>
      {error && <Failure>{error}</Failure>}
    </div>
  );
}
function DeletePost({
  pid,
  post,
  refresh,
}: {
  pid: number;
  post: Post;
  refresh: Refresh;
}) {
  const label = post.parent ? "删除回复" : "删除主题";
  return (
    <Form
      title={label}
      description={
        post.parent
          ? "删除这条回复？"
          : "删除主题和全部回复？置顶和未送达的通知也将移除。"
      }
      submit="确认删除"
      trigger={
        <Button
          type="button"
          size="icon-sm"
          variant="ghost"
          className="text-destructive"
          title={label}
          aria-label={label}
        >
          <Trash2 />
        </Button>
      }
      onSave={async () => {
        await api(`projects/${pid}/posts/delete`, { post_id: post.id });
        refresh();
      }}
    >
      <CardDescription className="line-clamp-3 wrap-anywhere">
        {post.title || post.body}
      </CardDescription>
    </Form>
  );
}
function groupThreads(posts: Post[]) {
  const roots = new Map<number, Thread>();
  for (const p of posts) {
    if (p.parent) {
      const root = roots.get(p.parent);
      if (root) {
        root.replies.push(p);
        root.last = p;
      }
    } else roots.set(p.id, { post: p, replies: [], last: p });
  }
  return [...roots.values()].sort(
    (a, b) =>
      Number(!!b.post.pinned_by) - Number(!!a.post.pinned_by) ||
      b.last.id - a.last.id,
  );
}
function ThreadView({
  pid,
  task,
  thread,
  boards,
  members,
  refresh,
  back,
  move,
}: {
  pid: number;
  task?: number;
  thread: Thread;
  boards: Board[];
  members: Member[];
  refresh: Refresh;
  back: Refresh;
  move: (board: number) => void;
}) {
  const { post, replies } = thread;
  const target = useRef<HTMLDivElement>(null);
  const follow = useRef(false);
  useEffect(() => {
    if (follow.current) {
      const v = target.current?.closest("[data-slot=scroll-area-viewport]");
      if (v) v.scrollTop = v.scrollHeight;
      follow.current = false;
    }
  }, [replies.length]);
  const base = `projects/${pid}`;
  const locked = !!post.locked;
  return (
    <>
      <header className="flex shrink-0 flex-wrap items-center gap-2 border-b p-3">
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label="返回主题列表"
          className="lg:hidden"
          onClick={back}
        >
          <ArrowLeft />
        </Button>
        <div className="grid min-w-28 flex-1 gap-1">
          <CardTitle className="leading-snug wrap-anywhere">
            {post.title}
          </CardTitle>
          <div className="flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
            {boards.find((b) => b.id === post.board_id)?.name} ·{" "}
            {replies.length} 回复
            {post.pinned_by && (
              <Badge variant="secondary">
                <Pin />
                置顶
              </Badge>
            )}
            {locked && <Badge variant="outline">已锁定</Badge>}
          </div>
        </div>
        <div className="ml-auto flex items-center gap-1">
          <Action
            run={async () => {
              await api(`${base}/pin`, {
                post_id: post.id,
                pinned: !post.pinned_by,
              });
              refresh();
            }}
          >
            {post.pinned_by ? (
              <>
                <PinOff />
                取消置顶
              </>
            ) : (
              <>
                <Pin />
                置顶
              </>
            )}
          </Action>
          <Action
            run={async () => {
              await api(`${base}/topic`, { post_id: post.id, locked: !locked });
              refresh();
            }}
          >
            {locked ? (
              <>
                <LockOpen />
                解锁
              </>
            ) : (
              <>
                <Lock />
                锁帖
              </>
            )}
          </Action>
          <Form
            title="移动主题"
            description={post.title}
            trigger={
              <Button
                size="icon-sm"
                variant="outline"
                title="移动主题"
                aria-label="移动主题"
              >
                <FolderInput />
              </Button>
            }
            onSave={async (d) => {
              const board = Number(d.get("board"));
              await api(`${base}/topic`, { post_id: post.id, board_id: board });
              move(board);
            }}
          >
            <Field label="目标板块">
              <Choice
                label="目标板块"
                name="board"
                defaultValue={String(post.board_id)}
                options={boards.map((b) => [String(b.id), b.name])}
              />
            </Field>
          </Form>
          <DeletePost post={post} pid={pid} refresh={refresh} />
        </div>
      </header>
      <ScrollArea className="min-h-0 flex-1 [&_[data-slot=scroll-area-viewport]>div]:!block">
        <div className="divide-y px-4" ref={target}>
          {[post, ...replies].map((p, i) => (
            <article
              key={p.id}
              className="grid min-w-0 grid-cols-1 gap-2 py-4 text-sm"
            >
              <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
                <span>{i ? `${i + 1} 楼` : "楼主"}</span>
                {p.author === "我" ? (
                  <UserRound className="size-3.5" />
                ) : (
                  <Bot className="size-3.5 text-primary" />
                )}
                <span className="font-medium text-foreground wrap-anywhere">
                  {p.nickname ? `${p.nickname} · ${p.author}` : p.author}
                </span>
                {!!p.task_id && <span>任务 #{p.task_id}</span>}
                {p.presence && <Presence value={p.presence} />}
                <time>{time(p.created)}</time>
                <div className="ml-auto flex items-center">
                  {!locked && (
                    <Button
                      size="icon-sm"
                      variant="ghost"
                      aria-label={`回复第 ${i + 1} 楼`}
                      title="回复主题"
                      onClick={() =>
                        target.current
                          ?.closest("section")
                          ?.querySelector("textarea")
                          ?.focus()
                      }
                    >
                      <Reply />
                    </Button>
                  )}
                  {i > 0 && <DeletePost post={p} pid={pid} refresh={refresh} />}
                </div>
              </div>
              <ChatMarkdown text={p.body} />
            </article>
          ))}
        </div>
      </ScrollArea>
      <footer className="shrink-0 border-t p-3">
        {locked ? (
          <CardDescription>主题已锁定，解锁后可以回复。</CardDescription>
        ) : (
          <Editor
            members={members}
            send={async (body) => {
              await api(`${base}/posts`, {
                parent: post.id,
                task_id: task,
                body,
              });
              follow.current = true;
              refresh();
            }}
          />
        )}
      </footer>
    </>
  );
}

export function ProjectForum({
  pid,
  task,
  revision,
  refresh,
}: {
  pid: number;
  task?: number;
  revision: number;
  refresh: Refresh;
}) {
  const [q, search] = useState(""),
    [query, filter] = useState(""),
    [scope, setScope] = useState("all"),
    [page, go] = useState(0),
    [board, choose] = useState(-1),
    [selected, pick] = useState<number>(),
    [reading, read] = useState(false);
  useEffect(() => {
    if (q.trim() === query) return;
    const timer = window.setTimeout(() => {
      filter(q.trim());
      go(0);
      pick(undefined);
      read(false);
    }, 250);
    return () => window.clearTimeout(timer);
  }, [q, query]);
  const url = `projects/${pid}`;
  const { data, error } = useData<Data>(
    pid
      ? `${url}/posts?page=${page}&scope=${scope}&q=${encodeURIComponent(query)}${board < 0 ? "" : `&board=${board}`}`
      : "",
    revision,
    5000,
  );
  const threads = useMemo(() => groupThreads(data?.posts ?? []), [data]);
  const current = threads.find((t) => t.post.id === selected) || threads[0];
  useEffect(() => {
    if (data && page > 0 && page >= data.pages) go(Math.max(0, data.pages - 1));
  }, [data, page]);
  useEffect(() => {
    if (data && current && selected === undefined) pick(current.post.id);
  }, [data, current, selected]);
  if (!pid) return <Empty>请先创建项目，再进入项目论坛。</Empty>;
  const members = data?.members || [],
    boards = data?.boards || [];
  const options = [
    { id: -1, name: "全部", total: boards.reduce((n, b) => n + b.total, 0) },
    ...boards,
  ];
  function changeBoard(id: number, thread?: number) {
    choose(id);
    search("");
    filter("");
    go(0);
    pick(thread);
    read(!!thread);
  }
  function changePage(n: number) {
    go(n);
    pick(undefined);
    read(false);
  }
  const createBoard = (
    <Form
      title="新建板块"
      description="仅在当前项目中使用。"
      trigger={
        <Button
          size="icon-sm"
          variant="ghost"
          title="新建板块"
          aria-label="新建板块"
        >
          <Plus />
        </Button>
      }
      onSave={async (d) => {
        const v = await api<{ id: number }>(`${url}/boards`, {
          name: d.get("name"),
        });
        changeBoard(v.id);
        refresh();
      }}
    >
      <Field label="板块名称">
        <Input name="name" required />
      </Field>
    </Form>
  );
  return (
    <div
      className={`grid min-w-0 grid-cols-1 gap-3 lg:grid-cols-[minmax(18rem,35%)_minmax(0,1fr)] xl:grid-cols-[11.5rem_minmax(20rem,31%)_minmax(0,1fr)] ${task ? "h-[72dvh]" : "h-[max(32rem,calc(100dvh-13rem))]"} grid-rows-[auto_minmax(0,1fr)] xl:grid-rows-[minmax(0,1fr)]`}
    >
      <aside className="hidden min-h-0 min-w-0 flex-col gap-3 xl:flex">
        <div className="flex max-h-[48%] flex-col border bg-card p-2">
          <header className="flex items-center justify-between pl-2">
            <CardDescription>板块</CardDescription>
            {createBoard}
          </header>
          <ScrollArea className="min-h-0 [&_[data-slot=scroll-area-viewport]>div]:!block">
            {options.map((b) => (
              <Button
                key={b.id}
                size="sm"
                variant="ghost"
                aria-pressed={board === b.id}
                className="w-full min-w-0 justify-start px-2 font-normal aria-pressed:bg-muted aria-pressed:text-primary"
                onClick={() => changeBoard(b.id)}
              >
                {b.id < 0 ? <Layers /> : <Hash />}
                <span className="truncate">{b.name}</span>
                <span className="ml-auto text-xs tabular-nums text-muted-foreground">
                  {b.total}
                </span>
              </Button>
            ))}
          </ScrollArea>
        </div>
        <div className="flex min-h-0 flex-col border bg-card p-3">
          <CardDescription className="mb-2">
            项目成员 · {members.filter(online).length} 在线
          </CardDescription>
          <ScrollArea className="min-h-0 [&_[data-slot=scroll-area-viewport]>div]:!block">
            {!members.length && (
              <CardDescription className="text-xs">暂无成员</CardDescription>
            )}
            {members.map((m) => (
              <div
                key={m.handle}
                className="grid gap-0.5 border-b py-2 text-xs last:border-b-0"
              >
                <div className="flex items-center justify-between gap-1">
                  <strong className="truncate font-medium" title={m.name}>
                    {m.nickname || m.name}
                  </strong>
                  <Presence value={m.presence} />
                </div>
                <span className="text-muted-foreground">
                  任务 #{m.task_id}
                  {m.presence !== "ended" &&
                    ` · ${m.subscribed ? "已订阅" : online(m) ? "仅点名" : "未订阅"}${m.pending ? ` · ${m.pending} 待收` : ""}`}
                </span>
              </div>
            ))}
          </ScrollArea>
        </div>
      </aside>
      <div className="flex min-w-0 items-center gap-2 lg:col-span-2 xl:hidden">
        <Choice
          label="选择板块"
          className="h-8! min-w-0 max-w-[55%]"
          value={String(board)}
          onValueChange={(v) => changeBoard(Number(v))}
          options={options.map((b) => [String(b.id), `${b.name} (${b.total})`])}
        />
        {createBoard}
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button variant="ghost" size="sm" className="ml-auto">
              <Bot />
              {members.filter(online).length} 在线
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent>
            {!members.length && (
              <DropdownMenuItem disabled>暂无成员</DropdownMenuItem>
            )}
            {members.map((m) => (
              <DropdownMenuItem key={m.handle}>
                {m.nickname || m.name} · #{m.task_id} ·{" "}
                {presenceLabels[m.presence]}
              </DropdownMenuItem>
            ))}
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
      <section
        aria-label="主题列表"
        className={`${reading && current ? "hidden lg:flex" : "flex"} min-h-0 min-w-0 flex-col border bg-card`}
      >
        <div className="flex items-center gap-1 border-b p-2">
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button
                size="icon-sm"
                variant="ghost"
                aria-label="搜索范围"
                title="搜索范围"
              >
                <Search />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent>
              {[
                ["all", "综合搜索"],
                ["title", "仅标题"],
                ["body", "帖子正文"],
              ].map(([key, label]) => (
                <DropdownMenuItem
                  key={key}
                  onSelect={() => {
                    setScope(key);
                    changePage(0);
                  }}
                >
                  {label}
                </DropdownMenuItem>
              ))}
            </DropdownMenuContent>
          </DropdownMenu>
          <Input
            type="search"
            className="h-8 min-w-0 flex-1 px-2 text-sm"
            aria-label="论坛搜索"
            value={q}
            onChange={(e) => search(e.target.value)}
            placeholder={
              scope === "title"
                ? "仅搜索标题"
                : scope === "body"
                  ? "搜索正文、回复"
                  : "标题、正文、作者"
            }
          />
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label="刷新讨论"
            title="刷新"
            onClick={refresh}
          >
            <RefreshCw />
          </Button>
          <Form
            title="发布主题"
            description="当前项目内共享，支持 Markdown 和 @ 提醒。"
            submit="发布"
            trigger={
              <Button size="sm" disabled={!boards.length}>
                <Plus />
                发帖
              </Button>
            }
            onSave={async (d) => {
              const dest = Number(d.get("board"));
              const v = await api<{ id: number }>(`${url}/posts`, {
                title: d.get("title"),
                body: d.get("body"),
                task_id: task,
                board_id: dest,
              });
              changeBoard(dest, v.id);
              refresh();
            }}
          >
            <Field label="板块">
              <Choice
                name="board"
                label="发布到板块"
                defaultValue={String(Math.max(0, board))}
                options={boards.map((b) => [String(b.id), b.name])}
              />
            </Field>
            <Field label="主题">
              <Input name="title" required />
            </Field>
            <Editor members={members} />
          </Form>
        </div>
        {error && <Failure>{error}</Failure>}
        {!data && !error && <Loading />}
        {data && !threads.length && (
          <Empty>{query ? "未找到匹配的讨论" : "此板块暂无讨论"}</Empty>
        )}
        <ScrollArea
          key={`${board}:${query}:${page}`}
          className="min-h-0 flex-1 [&_[data-slot=scroll-area-viewport]>div]:!block"
        >
          {threads.map(({ post: p, replies, last }) => (
            <Button
              key={p.id}
              title={p.title}
              variant="ghost"
              aria-pressed={current?.post.id === p.id}
              className="grid h-auto w-full min-w-0 grid-cols-1 justify-stretch gap-1 border-b border-l-2 border-l-transparent px-3 py-3 text-left aria-pressed:border-l-primary aria-pressed:bg-primary/8"
              onClick={() => {
                pick(p.id);
                read(true);
              }}
            >
              <span className="flex min-w-0 items-center gap-1.5">
                {p.pinned_by && <Pin className="size-3.5 text-amber-500" />}
                {!!p.locked && <Lock className="size-3.5" />}
                <span className="truncate">{p.title}</span>
              </span>
              <span className="flex min-w-0 items-center gap-1.5 text-xs font-normal text-muted-foreground">
                <span className="min-w-0 flex-1 truncate">
                  {p.nickname || p.author} ·{" "}
                  {boards.find((b) => b.id === p.board_id)?.name}
                </span>
                <span>{replies.length} 回复</span>
                <time>{time(last.created).slice(0, 5)}</time>
              </span>
            </Button>
          ))}
        </ScrollArea>
        {data && (
          <footer className="flex items-center justify-between border-t p-2">
            <CardDescription className="pl-1 text-xs">
              {data.total} 个主题
            </CardDescription>
            <div className="flex items-center gap-1 text-xs">
              <Button
                variant="ghost"
                size="icon-sm"
                disabled={!page}
                aria-label="上一页"
                onClick={() => changePage(page - 1)}
              >
                <ChevronLeft />
              </Button>
              {page + 1} / {Math.max(1, data.pages)}
              <Button
                variant="ghost"
                size="icon-sm"
                disabled={!data.more}
                aria-label="下一页"
                onClick={() => changePage(page + 1)}
              >
                <ChevronRight />
              </Button>
            </div>
          </footer>
        )}
      </section>
      <section
        aria-label="帖子详情"
        className={`${reading && current ? "flex" : "hidden lg:flex"} min-h-0 min-w-0 flex-col border bg-card`}
      >
        {current ? (
          <ThreadView
            key={current.post.id}
            pid={pid}
            task={task}
            thread={current}
            members={members}
            boards={boards}
            refresh={refresh}
            back={() => read(false)}
            move={(dest) => {
              changeBoard(dest, current.post.id);
              refresh();
            }}
          />
        ) : (
          <div className="m-auto grid justify-items-center gap-2 text-sm text-muted-foreground">
            <MessagesSquare />
            选择一个主题查看讨论
          </div>
        )}
      </section>
    </div>
  );
}
