import { useState } from "react";
import { BookOpen, ChevronLeft, ChevronRight, Search, Trash2 } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { CardDescription } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { FieldDescription } from "@/components/ui/field";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { api, labels, time, type Note } from "./api";
import { ChatMarkdown } from "./chat-markdown";
import {
  Empty,
  Failure,
  Field,
  Form,
  Loading,
  Panel,
  Status,
  useData,
  type Refresh,
} from "./common";

type Live = { revision: number; refresh: Refresh };

export function Skills({
  revision,
  refresh,
  select,
}: Live & { select: (id: number) => void }) {
  const [text, setText] = useState("");
  const [q, search] = useState("");
  const [page, setPage] = useState(1);
  const [selected, choose] = useState<Set<number>>(new Set());
  const [error, fail] = useState("");
  const { data, error: loadError } = useData<Note[]>(
    `knowledge?kind=skill&q=${encodeURIComponent(q)}`,
    revision,
  );
  const list = data || [];
  const pages = Math.max(1, Math.ceil(list.length / 20));
  const current = Math.min(page, pages);
  const shown = list.slice((current - 1) * 20, current * 20);
  const all = shown.length > 0 && shown.every((n) => selected.has(n.id));
  const some = shown.some((n) => selected.has(n.id));

  function toggle(ids: number[], on: boolean) {
    choose((old) => {
      const next = new Set(old);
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
  async function bulk(state: "active" | "archived") {
    if (!selected.size) return;
    fail("");
    try {
      await api("knowledge/batch", {
        kind: "skill",
        ids: Array.from(selected),
        state,
      });
      clear();
      refresh();
    } catch (e) {
      fail(String(e));
    }
  }

  return (
    <Panel
      title={`全局${labels.skill}`}
      action={
        <>
          {selected.size > 0 && (
            <>
              <Button size="sm" variant="outline" onClick={() => void bulk("active")}>
                批量恢复
              </Button>
              <Button size="sm" variant="outline" onClick={() => void bulk("archived")}>
                批量归档
              </Button>
              <Form
                title={`删除 ${selected.size} 个技能？`}
                description="删除后将从技能库和推荐索引中移除，且不可恢复。"
                submit="确认永久删除"
                trigger={
                  <Button size="sm" variant="destructive">
                    <Trash2 />
                    批量删除
                  </Button>
                }
                onSave={async () => {
                  await api("knowledge/delete", {
                    kind: "skill",
                    ids: Array.from(selected),
                  });
                  clear();
                  refresh();
                }}
              >
                <CardDescription className="wrap-anywhere">
                  技能编号：{Array.from(selected, (id) => `#${id}`).join("、")}
                </CardDescription>
              </Form>
            </>
          )}
          <Form
            title="新建技能"
            description="技能直接生效并跨项目推荐。请勿录入凭据和项目私有信息。"
            onSave={async (d) => {
              await api("knowledge", {
                kind: "skill",
                title: d.get("title"),
                body: d.get("body"),
              });
              search("");
              setText("");
              clear();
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
                placeholder="适用场景、步骤、验收标准"
              />
            </Field>
          </Form>
        </>
      }
    >
      <form
        className="flex gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          search(text.trim());
          setPage(1);
          clear();
        }}
      >
        <Input
          aria-label="技能检索"
          placeholder="输入代码标识符或中文关键词，按 BM25 推荐"
          value={text}
          onChange={(e) => {
            setText(e.target.value);
            if (!e.target.value) {
              search("");
              setPage(1);
              clear();
            }
          }}
        />
        <Button variant="outline">
          <Search />
          推荐
        </Button>
      </form>
      <FieldDescription>
        技能无需审核，保存后立即生效；勾选后可以批量归档、恢复或删除。
        {q && " 当前仅搜索已启用内容。"}
      </FieldDescription>
      {error && <Failure>{error}</Failure>}
      {loadError && <Failure>{loadError}</Failure>}
      {!data ? (
        <Loading />
      ) : !list.length ? (
        <Empty>{q ? "暂无匹配技能" : "暂无技能"}</Empty>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead className="w-10">
                <Checkbox
                  aria-label="全选技能"
                  checked={all ? true : some ? "indeterminate" : false}
                  onCheckedChange={(v) =>
                    toggle(shown.map((n) => n.id), v === true)
                  }
                />
              </TableHead>
              <TableHead>技能名称</TableHead>
              <TableHead>状态</TableHead>
              <TableHead>来源</TableHead>
              <TableHead>创建时间</TableHead>
              <TableHead className="text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {shown.map((n) => (
              <TableRow key={n.id}>
                <TableCell>
                  <Checkbox
                    aria-label={`选择技能 ${n.title}`}
                    checked={selected.has(n.id)}
                    onCheckedChange={(v) => toggle([n.id], v === true)}
                  />
                </TableCell>
                <TableCell className="max-w-md font-medium whitespace-normal wrap-anywhere">
                  #{n.id} · {n.title}
                  {n.score !== undefined && (
                    <Badge variant="outline">BM25 {n.score.toPrecision(3)}</Badge>
                  )}
                </TableCell>
                <TableCell>
                  <Status value={n.state} />
                </TableCell>
                <TableCell>
                  {n.source ? (
                    <Button
                      size="sm"
                      variant="link"
                      className="h-auto p-0"
                      onClick={() => select(n.source!)}
                    >
                      任务 #{n.source}
                    </Button>
                  ) : (
                    "手动"
                  )}
                </TableCell>
                <TableCell>{time(n.created)}</TableCell>
                <TableCell className="text-right">
                  <Dialog>
                    <DialogTrigger asChild>
                      <Button size="sm" variant="outline">
                        <BookOpen />
                        查看
                      </Button>
                    </DialogTrigger>
                    <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-3xl">
                      <DialogHeader>
                        <DialogTitle className="wrap-anywhere">
                          {n.title}
                        </DialogTitle>
                        <DialogDescription>
                          {time(n.created)} · {labels[n.state] || n.state}
                        </DialogDescription>
                      </DialogHeader>
                      <ChatMarkdown text={n.body} />
                    </DialogContent>
                  </Dialog>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
      {list.length > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-2 text-sm text-muted-foreground">
          <span>
            共 {list.length} 项{selected.size > 0 && `，已选 ${selected.size} 项（跨页保留）`}
          </span>
          <div className="flex items-center gap-2">
            <Button
              size="sm"
              variant="outline"
              disabled={current <= 1}
              onClick={() => setPage(current - 1)}
            >
              <ChevronLeft />
              上一页
            </Button>
            <span>
              第 {current} / {pages} 页
            </span>
            <Button
              size="sm"
              variant="outline"
              disabled={current >= pages}
              onClick={() => setPage(current + 1)}
            >
              下一页
              <ChevronRight />
            </Button>
          </div>
        </div>
      )}
    </Panel>
  );
}
