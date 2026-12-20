import { useEffect, useState } from "react";
import { Code2, Search, Trash2, TriangleAlert } from "lucide-react";
import { Alert, AlertTitle, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import {
  Table,
  TableHeader,
  TableHead,
  TableBody,
  TableRow,
  TableCell,
} from "@/components/ui/table";
import { Checkbox } from "@/components/ui/checkbox";
import { api, time } from "./api";
import {
  Panel,
  Form,
  Field,
  Loading,
  Empty,
  Failure,
  useData,
  type Refresh,
} from "./common";

type Script = {
  id: number;
  name: string;
  description: string;
  code: string;
  parameters: string;
  revision: number;
  author: string;
  updated: number;
};
function Editor({ script, refresh }: { script?: Script; refresh: Refresh }) {
  return (
    <Form
      title={script ? "编辑 Python 工具" : "新建 Python 工具"}
      description="全局复用，在客户端的外部 Python 执行。使用 args 读取输入参数，用 print 返回结果。不会在管理端执行。"
      trigger={
        script ? (
          <Button size="sm" variant="outline">
            <Code2 />
            查看 / 编辑
          </Button>
        ) : undefined
      }
      onSave={async (d) => {
        let parameters;
        try {
          parameters = JSON.parse(String(d.get("parameters")));
        } catch {
          throw Error("参数结构不是有效 JSON");
        }
        await api("python-tools", {
          id: script?.id,
          revision: script?.revision,
          ...Object.fromEntries(d),
          parameters,
        });
        refresh();
      }}
    >
      <Field label="工具名称">
        <Input
          name="name"
          required
          pattern="[a-z][a-z0-9_]{0,40}"
          defaultValue={script?.name}
          placeholder="count_lines"
        />
      </Field>
      <Field label="用途说明">
        <Input name="description" required defaultValue={script?.description} />
      </Field>
      <Field label="Python 代码">
        <Textarea
          name="code"
          className="min-h-52 font-mono text-xs"
          required
          defaultValue={
            script?.code ||
            'from pathlib import Path\nprint(Path(args["path"]).read_text(encoding="utf-8"))'
          }
        />
      </Field>
      <Field label="输入参数说明（JSON Schema）">
        <Textarea
          name="parameters"
          className="min-h-24 font-mono text-xs"
          required
          defaultValue={
            script?.parameters ||
            '{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}'
          }
        />
      </Field>
    </Form>
  );
}
export default function PythonTools({
  revision,
  refresh,
}: {
  revision: number;
  refresh: Refresh;
}) {
  const [text, setText] = useState(""),
    [q, search] = useState(""),
    [page, go] = useState(0);
  type Version = Pick<Script, "id" | "name" | "revision">;
  const [chosen, choose] = useState(new Map<number, Version>());
  function toggle(items: Version[], on: boolean) {
    choose((old) => {
      const next = new Map(old);
      for (const { id, name, revision } of items) {
        if (on) next.set(id, { id, name, revision });
        else next.delete(id);
      }
      return next;
    });
  }
  function clear() {
    choose(new Map());
  }
  function updated() {
    clear();
    refresh();
  }
  const { data, error } = useData<{ tools: Script[]; more: boolean }>(
    `python-tools?page=${page}&q=${encodeURIComponent(q)}`,
    revision,
    5000,
  );
  useEffect(() => {
    if (data && !data.tools.length && page > 0) go(page - 1);
  }, [data, page]);
  const visible = data?.tools || [];
  const selected = (s: Version) => chosen.get(s.id)?.revision === s.revision;
  const all = visible.length > 0 && visible.every(selected);
  return (
    <>
      <Alert>
        <TriangleAlert />
        <AlertTitle>客户端执行 · 无沙箱</AlertTitle>
        <AlertDescription>
          Python
          以客户端当前用户权限运行，可读写文件和调用系统命令。全局工具不设数量上限，但会增加使用成本，请仅保存可信代码。通过
          use_python_tool 按 ID 使用，不改变模型原生工具列表。
        </AlertDescription>
      </Alert>
      <Panel
        title="全局自建工具"
        action={
          <>
            {!!chosen.size && (
              <>
                <Button size="sm" variant="ghost" onClick={clear}>
                  取消选择
                </Button>
                <Form
                  title={`删除 ${chosen.size} 个全局工具？`}
                  description="所有项目将无法继续调用这些工具，已在执行的版本不受影响。任一版本变化将取消整批删除。"
                  submit="确认永久删除"
                  trigger={
                    <Button size="sm" variant="destructive">
                      <Trash2 />
                      删除所选 ({chosen.size})
                    </Button>
                  }
                  onSave={async () => {
                    await api("python-tools/delete", {
                      confirm: true,
                      items: Array.from(
                        chosen.values(),
                        ({ id, revision }) => ({ id, revision }),
                      ),
                    });
                    updated();
                    go(0);
                  }}
                >
                  <div className="max-h-48 overflow-auto text-sm">
                    {Array.from(chosen.values(), (s) => (
                      <p key={s.id}>
                        #{s.id} · {s.name} · v{s.revision}
                      </p>
                    ))}
                  </div>
                </Form>
              </>
            )}
            <Editor refresh={updated} />
          </>
        }
      >
        <form
          className="flex gap-2"
          onSubmit={(e) => {
            e.preventDefault();
            clear();
            search(text.trim());
            go(0);
          }}
        >
          <Input
            type="search"
            aria-label="搜索自建工具"
            placeholder="按名称、用途搜索"
            value={text}
            onChange={(e) => {
              setText(e.target.value);
              if (!e.target.value) {
                clear();
                search("");
                go(0);
              }
            }}
          />
          <Button variant="outline">
            <Search />
            搜索
          </Button>
        </form>
        {error ? (
          <Failure>{error}</Failure>
        ) : !data ? (
          <Loading />
        ) : (
          <>
            {(page > 0 || data.more) && (
              <div>
                <Form
                  title="全选匹配工具"
                  description="按当前搜索条件跨页选择，不会删除工具。"
                  submit="全选"
                  trigger={
                    <Button size="sm" variant="outline">
                      跨页全选
                    </Button>
                  }
                  onSave={async () => {
                    const items = await api<Version[]>(
                      `python-tools?selection=1&q=${encodeURIComponent(q)}`,
                    );
                    choose(new Map(items.map((v) => [v.id, v])));
                  }}
                >
                  {q || "全部工具"}
                </Form>
              </div>
            )}
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead className="w-10">
                    <Checkbox
                      aria-label="全选本页工具"
                      checked={
                        all ||
                        (visible.some(selected) ? "indeterminate" : false)
                      }
                      disabled={!visible.length}
                      onCheckedChange={(v) => toggle(visible, v === true)}
                    />
                  </TableHead>
                  <TableHead>工具名称</TableHead>
                  <TableHead>版本</TableHead>
                  <TableHead>用途说明</TableHead>
                  <TableHead>创建者</TableHead>
                  <TableHead>更新时间</TableHead>
                  <TableHead className="text-right">操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {!visible.length && (
                  <TableRow>
                    <TableCell colSpan={7}>
                      <Empty>
                        暂无工具。你或 Agent 保存工具后会显示在这里。
                      </Empty>
                    </TableCell>
                  </TableRow>
                )}
                {visible.map((s) => (
                  <TableRow
                    key={s.id}
                    data-state={selected(s) ? "selected" : undefined}
                  >
                    <TableCell>
                      <Checkbox
                        aria-label={`选择工具 ${s.name}`}
                        checked={selected(s)}
                        onCheckedChange={(v) => toggle([s], v === true)}
                      />
                    </TableCell>
                    <TableCell className="font-medium">
                      #{s.id} · {s.name}
                    </TableCell>
                    <TableCell>
                      <Badge variant="secondary">v{s.revision}</Badge>
                    </TableCell>
                    <TableCell className="max-w-lg whitespace-normal wrap-anywhere">
                      {s.description}
                    </TableCell>
                    <TableCell>{s.author}</TableCell>
                    <TableCell>{time(s.updated)}</TableCell>
                    <TableCell>
                      <div className="flex items-center justify-end gap-2">
                        <Editor script={s} refresh={updated} />
                        <Form
                          title="删除全局工具"
                          description={`删除 ${s.name}？所有 Agent 均无法再次按此 ID 调用。已在执行的版本不受影响。`}
                          submit="确认删除"
                          trigger={
                            <Button
                              aria-label="删除工具"
                              size="icon-sm"
                              variant="ghost"
                            >
                              <Trash2 />
                            </Button>
                          }
                          onSave={async () => {
                            await api("python-tools/delete", {
                              id: s.id,
                              revision: s.revision,
                            });
                            updated();
                          }}
                        >
                          {null}
                        </Form>
                      </div>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </>
        )}
        {(page > 0 || data?.more) && (
          <div className="flex items-center justify-end gap-3">
            <Button
              variant="outline"
              disabled={!page}
              onClick={() => go(page - 1)}
            >
              上一页
            </Button>
            <span>第 {page + 1} 页</span>
            <Button
              variant="outline"
              disabled={!data?.more}
              onClick={() => go(page + 1)}
            >
              下一页
            </Button>
          </div>
        )}
      </Panel>
    </>
  );
}
