import { useEffect, useState } from "react";
import {
  ChevronRight,
  FileText,
  Folder,
  FolderOpen,
  FolderPlus,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  Trash2,
  X,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { CardDescription } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Textarea } from "@/components/ui/textarea";
import { api, time, type Note } from "./api";
import {
  Action,
  Choice,
  Empty,
  Failure,
  Field,
  Form,
  Loading,
  Panel,
  type Refresh,
} from "./common";
import { ChatMarkdown, CopyText } from "./chat-markdown";

type Entry = {
  path: string;
  title?: string;
  folder?: boolean;
  hash?: string;
  source?: number;
  updated?: number;
  preview?: string;
  line?: number;
  score?: number;
};
type Document = Entry & { title: string; body: string; hash: string };
type Page = { items: Entry[]; more: boolean; total: number };
type BrowserProps = {
  revision: number;
  refresh: Refresh;
  select: (id: number) => void;
};
type TreeState = {
  revision: number;
  current: string;
  expanded: Set<string>;
  choose: (entry: Entry) => void;
  toggle: (path: string) => void;
  locked: boolean;
};
const root: Entry = { path: "", folder: true };
const parent = (p: string) => p.slice(0, Math.max(0, p.lastIndexOf("/")));
const basename = (p: string) => p.split("/").at(-1) || "work-memory";

function useEntries(
  path: string,
  action: string,
  query: string,
  page: number,
  revision: number,
) {
  const [data, set] = useState<Page>(),
    [error, fail] = useState("");
  useEffect(() => {
    const ctrl = new AbortController();
    set(undefined);
    fail("");
    async function load(): Promise<Page> {
      if (action === "bm25") {
        const notes = await api<Note[]>(
          `knowledge?kind=memory&q=${encodeURIComponent(query)}`,
          undefined,
          ctrl.signal,
        );
        const items = notes
          .filter((m) => m.path)
          .map((m) => ({ ...m, path: m.path!, preview: m.body.slice(0, 140) }));
        return { items, more: false, total: items.length };
      }
      return api<Page>("memory", { action, path, query, page }, ctrl.signal);
    }
    load()
      .then((v) => {
        if (!ctrl.signal.aborted) set(v);
      })
      .catch((e) => {
        if (!ctrl.signal.aborted) fail(String(e));
      });
    return () => ctrl.abort();
  }, [path, action, query, page, revision]);
  return { data, error };
}

function TreeRow({ item, tree }: { item: Entry; tree: TreeState }) {
  const open = tree.expanded.has(item.path),
    active = item.path === tree.current;
  const Icon = item.folder ? (open ? FolderOpen : Folder) : FileText;
  return (
    <li className="min-w-0">
      <div
        className={`flex min-w-0 items-center gap-0.5 ${active ? "bg-primary/10 text-primary" : "hover:bg-muted"}`}
      >
        {item.folder && (
          <Button
            variant="ghost"
            size="icon-sm"
            className="w-6"
            aria-expanded={open}
            aria-label={`${open ? "折叠" : "展开"} ${basename(item.path)}`}
            onClick={() => tree.toggle(item.path)}
          >
            <ChevronRight
              className={`size-3.5 transition-transform ${open ? "rotate-90" : ""}`}
            />
          </Button>
        )}
        <Button
          type="button"
          variant="ghost"
          title={
            item.title
              ? `${item.title}\n${item.path}`
              : item.path || "work-memory"
          }
          aria-pressed={active}
          size="sm"
          disabled={tree.locked && !active}
          className={`min-w-0 flex-1 shrink justify-start gap-2 px-1! font-normal hover:bg-transparent ${item.folder ? "" : "ml-6"} ${active ? "font-medium" : ""}`}
          onClick={() => tree.choose(item)}
        >
          <Icon className={active ? "" : "text-muted-foreground"} />
          <span className="truncate">{item.title || basename(item.path)}</span>
        </Button>
      </div>
      {item.folder && open && (
        <div className="ml-3 min-w-0 border-l pl-1">
          <Directory key={item.path} path={item.path} tree={tree} />
        </div>
      )}
    </li>
  );
}
function Directory({ path, tree }: { path: string; tree: TreeState }) {
  const [page, go] = useState(0);
  const { data, error } = useEntries(path, "list", "", page, tree.revision);
  useEffect(() => {
    if (data && !data.items.length && page > 0) go(page - 1);
  }, [data, page]);
  if (error) return <Failure>{error}</Failure>;
  if (!data)
    return <CardDescription className="p-2 text-xs">读取中…</CardDescription>;
  if (!data.items.length)
    return <CardDescription className="p-2 text-xs">空目录</CardDescription>;
  const items = [...data.items].sort(
    (a, b) => Number(!!b.folder) - Number(!!a.folder),
  );
  return (
    <>
      <ul className="min-w-0">
        {items.map((item) => (
          <TreeRow key={item.path} item={item} tree={tree} />
        ))}
      </ul>
      {(page > 0 || data.more) && (
        <div className="flex flex-wrap items-center justify-between gap-1 py-1">
          <Button
            variant="ghost"
            size="sm"
            disabled={!page}
            onClick={() => go(page - 1)}
          >
            上一页
          </Button>
          <span className="text-xs text-muted-foreground">
            {page + 1} / {Math.ceil(data.total / 30)}
          </span>
          <Button
            variant="ghost"
            size="sm"
            disabled={!data.more}
            onClick={() => go(page + 1)}
          >
            下一页
          </Button>
        </div>
      )}
    </>
  );
}
function Matches({
  query,
  mode,
  tree,
}: {
  query: string;
  mode: string;
  tree: TreeState;
}) {
  const [page, go] = useState(0);
  const { data, error } = useEntries("", mode, query, page, tree.revision);
  useEffect(() => {
    if (data && !data.items.length && page > 0) go(page - 1);
  }, [data, page]);
  if (!data) return <Loading error={error} />;
  if (!data.items.length) return <Empty>没有匹配项</Empty>;
  return (
    <div className="grid min-w-0 grid-cols-1 gap-1">
      <CardDescription className="px-2 py-1 text-xs">
        {data.total} 条匹配
      </CardDescription>
      {data.items.map((m, i) => (
        <Button
          key={`${m.path}:${i}`}
          variant="ghost"
          disabled={tree.locked}
          aria-pressed={tree.current === m.path}
          onClick={() => tree.choose(m)}
          className="grid h-auto min-w-0 grid-cols-1 justify-stretch gap-1 p-2 text-left font-normal whitespace-normal aria-pressed:bg-primary/10"
        >
          {m.title && (
            <span className="font-medium wrap-anywhere">{m.title}</span>
          )}
          <span className="text-xs text-muted-foreground wrap-anywhere">
            {m.path}
            {m.line ? `:${m.line}` : ""}
          </span>
          {m.preview && (
            <span className="line-clamp-2 text-xs text-muted-foreground wrap-anywhere">
              {m.preview}
            </span>
          )}
          {m.score != null && (
            <span className="text-xs text-muted-foreground">
              BM25 · {m.score.toPrecision(3)}
            </span>
          )}
        </Button>
      ))}
      {(page > 0 || data.more) && (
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
            disabled={!data.more}
            onClick={() => go(page + 1)}
          >
            下一页
          </Button>
        </div>
      )}
    </div>
  );
}

type Edit = { title: string; body: string; hash: string };
function EntryActions({
  entry,
  changed,
}: {
  entry: Entry;
  changed: (item: Entry) => void;
}) {
  return (
    <>
      <Form
        title="移动或重命名"
        description={entry.path}
        trigger={
          <Button variant="outline" size="sm">
            移动
          </Button>
        }
        onSave={async (d) => {
          const v = await api<Entry>("memory", {
            action: "move",
            path: entry.path,
            to: d.get("to"),
            hash: entry.hash,
          });
          changed({ ...entry, path: v.path });
        }}
      >
        <Field label="新路径">
          <Input required name="to" defaultValue={entry.path} />
        </Field>
      </Form>
      <Form
        title={entry.folder ? "删除文件夹" : "删除记忆"}
        description={`将 ${entry.path}${entry.folder ? " 和全部子项" : ""} 移至回收站，停止推荐。`}
        submit="确认删除"
        trigger={
          <Button
            variant="outline"
            size="icon-sm"
            aria-label="删除"
            title="删除"
          >
            <Trash2 />
          </Button>
        }
        onSave={async () => {
          await api("memory", {
            action: "delete",
            path: entry.path,
            hash: entry.hash,
          });
          changed({ path: parent(entry.path), folder: true });
        }}
      >
        {null}
      </Form>
    </>
  );
}
function Reader({
  item,
  select,
  revision,
  changed,
  editing,
  setEditing,
}: {
  item: Entry;
  select: (id: number) => void;
  revision: number;
  changed: (item: Entry) => void;
  editing: boolean;
  setEditing: (editing: boolean) => void;
}) {
  const [file, setFile] = useState<Document>(),
    [draft, write] = useState<Edit>(),
    [error, fail] = useState(""),
    [saving, wait] = useState(false),
    [preview, show] = useState(false);
  useEffect(() => {
    if (item.folder || editing) return;
    const ctrl = new AbortController();
    fail("");
    api<Document>("memory", { action: "read", path: item.path }, ctrl.signal)
      .then((data) => {
        if (!ctrl.signal.aborted) setFile(data);
      })
      .catch((e) => {
        if (!ctrl.signal.aborted) fail(String(e));
      });
    return () => ctrl.abort();
  }, [item.path, item.folder, revision, editing]);
  useEffect(() => {
    if (!editing) return;
    const block = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = true;
    };
    window.addEventListener("beforeunload", block);
    return () => window.removeEventListener("beforeunload", block);
  }, [editing]);
  const content = draft || file;
  async function save() {
    if (!draft || saving) return;
    wait(true);
    fail("");
    try {
      const saved = await api<{ hash: string }>("memory", {
        action: "replace",
        path: item.path,
        ...draft,
      });
      setFile({ ...item, ...draft, hash: saved.hash });
      write(undefined);
      setEditing(false);
      changed({
        ...item,
        title: draft.title,
        hash: saved.hash,
        updated: Math.floor(Date.now() / 1000),
      });
    } catch (e) {
      fail(String(e));
    } finally {
      wait(false);
    }
  }
  return (
    <section
      aria-label="记忆文档"
      className="flex h-[max(24rem,60dvh)] min-h-0 min-w-0 flex-col bg-card lg:h-full"
    >
      <header className="flex min-h-[53px] shrink-0 flex-wrap items-center gap-2 border-b px-3 py-2 [&_button]:h-8">
        {item.folder ? (
          <FolderOpen className="size-4 text-muted-foreground" />
        ) : (
          <FileText className="size-4 text-primary" />
        )}
        <span className="min-w-24 flex-1 truncate text-sm" title={item.path}>
          {item.path || "工作记忆"}
        </span>
        {editing ? (
          <>
            <Button
              variant="ghost"
              size="sm"
              disabled={saving}
              onClick={() => show(!preview)}
            >
              {preview ? "返回编辑" : "预览"}
            </Button>
            <Button
              variant="outline"
              size="sm"
              disabled={saving}
              onClick={() => {
                write(undefined);
                setEditing(false);
                fail("");
              }}
            >
              取消
            </Button>
            <Button
              size="sm"
              disabled={saving || !draft?.body.trim() || !draft.title.trim()}
              onClick={save}
            >
              保存修改
            </Button>
          </>
        ) : (
          <>
            {file && (
              <>
                <CopyText
                  text={`# ${file.title}\n\n${file.body}`}
                  label="复制 Markdown"
                />
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => {
                    write({
                      title: file.title,
                      body: file.body,
                      hash: file.hash,
                    });
                    setEditing(true);
                    show(false);
                  }}
                >
                  <Pencil />
                  编辑
                </Button>
              </>
            )}
            {!!item.path && (item.folder || file) && (
              <EntryActions entry={file || item} changed={changed} />
            )}
          </>
        )}
      </header>
      {error && <Failure>{error}</Failure>}
      {item.folder ? (
        <div className="flex min-h-60 flex-1 items-center justify-center">
          <Empty>选择 Markdown 文件查看内容，或在当前目录新建记忆。</Empty>
        </div>
      ) : !content ? (
        !error && <Loading />
      ) : draft && !preview ? (
        <div className="flex min-h-0 flex-1 flex-col gap-3 p-4">
          <Input
            aria-label="标题"
            value={draft.title}
            disabled={saving}
            onChange={(e) => write({ ...draft, title: e.target.value })}
          />
          <Textarea
            aria-label="Markdown 正文"
            className="min-h-56 flex-1 resize-none font-mono leading-6"
            value={draft.body}
            disabled={saving}
            onChange={(e) => write({ ...draft, body: e.target.value })}
          />
          <CardDescription className="text-xs">
            支持 Markdown，保存前校验版本。旧版会移至回收站。
          </CardDescription>
        </div>
      ) : (
        <ScrollArea className="min-h-0 flex-1 [&_[data-slot=scroll-area-viewport]>div]:!block">
          <article className="grid min-w-0 grid-cols-1 gap-5 p-4 md:p-6">
            <div className="grid gap-2 border-b pb-4">
              <h2 className="text-xl font-semibold tracking-tight wrap-anywhere">
                {content.title}
              </h2>
              {(item.updated || item.source) && (
                <div className="flex flex-wrap items-center gap-3 text-xs text-muted-foreground">
                  {item.updated && <span>更新于 {time(item.updated)}</span>}
                  {!!item.source && (
                    <Button
                      size="sm"
                      variant="link"
                      className="h-auto p-0 text-xs"
                      onClick={() => select(item.source!)}
                    >
                      来源任务 #{item.source}
                    </Button>
                  )}
                </div>
              )}
            </div>
            <ChatMarkdown text={content.body} />
          </article>
        </ScrollArea>
      )}
    </section>
  );
}

export function MemoryExplorer({ revision, refresh, select }: BrowserProps) {
  const [item, pick] = useState<Entry>(root),
    [expanded, expand] = useState(new Set([""])),
    [editing, lock] = useState(false);
  const [mode, setMode] = useState("find"),
    [text, type] = useState(""),
    [query, search] = useState("");
  const dir = item.folder ? item.path : parent(item.path);
  const prefix = dir ? dir + "/" : "";
  function focus(next: Entry, reset: boolean) {
    pick(next);
    const paths = new Set(reset ? [""] : expanded);
    let path = next.folder ? next.path : parent(next.path);
    while (path) {
      paths.add(path);
      path = parent(path);
    }
    paths.add("");
    expand(paths);
    if (reset || next.folder) {
      type("");
      search("");
    }
  }
  function choose(next: Entry) {
    if (!editing) focus(next, false);
  }
  function changed(next: Entry) {
    lock(false);
    focus(next, true);
    refresh();
  }
  function toggle(path: string) {
    const next = new Set(expanded);
    if (!next.delete(path)) next.add(path);
    expand(next);
  }
  const tree = {
    current: item.path,
    expanded,
    toggle,
    choose,
    revision,
    locked: editing,
  };
  return (
    <Panel
      title="工作记忆"
      action={
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <Action
            run={async () => {
              await api("memory", { action: "refresh" });
              refresh();
            }}
          >
            <RefreshCw />
            同步索引
          </Action>
          <Form
            title="新建文件夹"
            description="在工作记忆下创建目录，支持多级路径。"
            trigger={
              <Button size="sm" variant="outline" disabled={editing}>
                <FolderPlus />
                新建文件夹
              </Button>
            }
            onSave={async (d) => {
              const v = await api<Entry>("memory", {
                action: "mkdir",
                path: d.get("path"),
              });
              changed({ ...v, folder: true });
            }}
          >
            <Field label="目录路径">
              <Input name="path" required defaultValue={prefix} />
            </Field>
          </Form>
          <Form
            title="新建记忆"
            description="以 Markdown 格式保存，立即参与推荐。请勿写入凭据与项目私有信息。"
            trigger={
              <Button size="sm" disabled={editing}>
                <Plus />
                新建记忆
              </Button>
            }
            onSave={async (d) => {
              const v = await api<Entry>("memory", {
                action: "create",
                ...Object.fromEntries(d),
              });
              changed(v);
            }}
          >
            <Field label="文件路径">
              <Input
                name="path"
                defaultValue={prefix}
                placeholder="前端/分页.md"
                required
              />
            </Field>
            <Field label="标题">
              <Input name="title" required />
            </Field>
            <Field label="正文">
              <Textarea rows={7} name="body" required />
            </Field>
          </Form>
        </div>
      }
    >
      <div className="grid min-w-0 grid-cols-1 overflow-hidden border lg:h-[clamp(26rem,calc(100dvh-22rem),54rem)] lg:grid-cols-[minmax(16rem,28%)_minmax(0,1fr)]">
        <aside
          aria-label="记忆目录"
          className="flex h-60 min-h-0 min-w-0 flex-col border-b bg-muted/30 lg:h-full lg:border-r lg:border-b-0"
        >
          <form
            className="grid grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-1.5 border-b p-2"
            onSubmit={(e) => {
              e.preventDefault();
              search(text.trim());
            }}
          >
            <Choice
              className="px-2"
              label="记忆搜索方式"
              value={mode}
              onValueChange={setMode}
              options={[
                ["find", "find"],
                ["grep", "grep"],
                ["bm25", "BM25"],
              ]}
            />
            <div className="relative min-w-0">
              <Input
                aria-label="记忆检索"
                placeholder={
                  { find: "查路径", grep: "查正文", bm25: "查相关记忆" }[mode]
                }
                className="px-2 pr-7"
                value={text}
                onChange={(e) => {
                  type(e.target.value);
                  if (!e.target.value) search("");
                }}
              />
              {text && (
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label="清空搜索"
                  className="absolute top-1/2 right-1 -translate-y-1/2"
                  onClick={() => {
                    type("");
                    search("");
                  }}
                >
                  <X />
                </Button>
              )}
            </div>
            <Button
              type="submit"
              size="icon"
              variant="outline"
              aria-label="搜索"
            >
              <Search />
            </Button>
          </form>
          <ScrollArea className="min-h-0 flex-1 [&_[data-slot=scroll-area-viewport]>div]:!block">
            <nav aria-label="记忆文件树" className="min-w-0 p-2">
              {query ? (
                <Matches
                  key={`${mode}:${query}`}
                  mode={mode}
                  query={query}
                  tree={tree}
                />
              ) : (
                <ul>
                  <TreeRow tree={tree} item={root} />
                </ul>
              )}
            </nav>
          </ScrollArea>
        </aside>
        <Reader
          key={item.path}
          item={item}
          revision={revision}
          editing={editing}
          setEditing={lock}
          select={select}
          changed={changed}
        />
      </div>
    </Panel>
  );
}
