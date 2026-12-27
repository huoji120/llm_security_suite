import { useEffect, useState } from "react";
import { BindingFields } from "./clients";
import {
  Box,
  Braces,
  Clipboard,
  KeyRound,
  Plus,
  RefreshCw,
  Settings2,
  Trash2,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import { Checkbox } from "@/components/ui/checkbox";
import { ModelFields, readParameters } from "./model-fields";
import {
  Field as FormField,
  FieldLabel,
  FieldDescription,
} from "@/components/ui/field";
import {
  Item,
  ItemContent,
  ItemMedia,
  ItemActions,
  ItemTitle,
  ItemDescription,
} from "@/components/ui/item";
import {
  Table,
  TableHeader,
  TableHead,
  TableBody,
  TableRow,
  TableCell,
} from "@/components/ui/table";
import { useSelection } from "./selection";
import { Alert, AlertTitle, AlertDescription } from "@/components/ui/alert";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import {
  api,
  numbers,
  time,
  type State,
  type Project,
  type Prompt,
  type Task,
} from "./api";
import {
  Action,
  BudgetFields,
  Choice,
  Failure,
  Empty,
  Field,
  Form,
  Loading,
  Pagination,
  Panel,
  useData,
  usePagination,
  type Refresh,
} from "./common";

type Props = { state: State; refresh: Refresh };
function agentPolicy(d: FormData) {
  const agents = Number(d.get("agents"));
  const agent_models = d.getAll("agent_models").map(Number);
  if (agents > 1 && !agent_models.length)
    throw Error("请勾选至少一个子 Agent 模型，或将人数上限设为 1");
  return { model_id: Number(d.get("model_id")), agents, agent_models };
}
function TeamFields({ state, project }: { state: State; project?: Project }) {
  const [limit, setLimit] = useState(String(project?.agents ?? 2));
  const primary = project?.model_id || state.models.find((m) => m.ready)?.id;
  const [pool, choose] = useState<number[]>(
    project?.agent_models.length
      ? project.agent_models
      : primary
        ? [primary]
        : [],
  );
  if (!state.models.some((m) => m.ready))
    return (
      <FieldDescription>
        尚无可用模型。可先建立项目，再配置 Agent。
      </FieldDescription>
    );
  return (
    <>
      <div className="grid min-w-0 gap-4 sm:grid-cols-[minmax(0,1fr)_9rem]">
        <Field label="主 Agent 模型">
          <Choice
            name="model_id"
            label="主 Agent 模型"
            className="min-w-0 w-full"
            defaultValue={String(primary)}
            required
            options={state.models.map((m) => [
              String(m.id),
              `${m.name} · ${m.model}`,
              !m.ready,
            ])}
          />
        </Field>
        <Field label="Agent 总数上限">
          <Input
            name="agents"
            type="number"
            required
            min={1}
            max={12}
            value={limit}
            onChange={(e) => setLimit(e.target.value)}
          />
        </Field>
      </div>
      <FieldDescription>
        启动时只有 1 个主 Agent，
        {Number(limit) > 1
          ? `可按需创建最多 ${Number(limit) - 1} 个子 Agent。`
          : "不创建子 Agent。"}
        主 Agent 分阶段汇总，提交报告后继续审查。
      </FieldDescription>
      {Number(limit) > 1 && (
        <FormField>
          <FieldLabel>子 Agent 可用模型 · 已选 {pool.length} 个</FieldLabel>
          <div className="grid max-h-48 gap-3 overflow-y-auto py-1">
            {state.models.map((m) => (
              <FieldLabel
                key={m.id}
                className="flex items-center gap-2 font-normal wrap-anywhere"
              >
                <Checkbox
                  name="agent_models"
                  value={String(m.id)}
                  disabled={!m.ready}
                  checked={pool.includes(m.id)}
                  onCheckedChange={(v) =>
                    choose(
                      v === true
                        ? [...pool, m.id]
                        : pool.filter((id) => id !== m.id),
                    )
                  }
                />
                {m.name} · {m.model}
                {!m.ready && "（缺少密钥）"}
              </FieldLabel>
            ))}
          </div>
          <FieldDescription>
            可多选，同一模型可供多个子 Agent 使用。子 Agent
            通过项目论坛协作，不能继续创建成员。
          </FieldDescription>
        </FormField>
      )}
    </>
  );
}
function TeamSettings({ p, state, refresh }: Props & { p: Project }) {
  return (
    <Form
      title="Agent 配置"
      description={`${p.name} · 新建的手动、定时和 CI 任务使用此配置，已入队的任务不变。`}
      trigger={
        <Button variant="outline" size="sm">
          <Settings2 />
          Agent 配置
        </Button>
      }
      onSave={async (d) => {
        if (!d.get("model_id")) throw Error("请先添加可用模型");
        await api(`projects/${p.id}/agents`, agentPolicy(d));
        refresh();
      }}
    >
      <TeamFields state={state} project={p} />
    </Form>
  );
}
export function NewProject({
  state,
  refresh,
  project,
}: Props & { project?: Project }) {
  return (
    <Form
      title={project ? "重新绑定" : "新建项目"}
      description={
        project
          ? "重新绑定将关闭自动扫描，清除原 CI 令牌和同步起点。历史任务仍保留。"
          : "选择在线客户端，填写本地目录并测试；Git 项目由服务端指定仓库地址和扫描分支，客户端自动拉取到本地目录。"
      }
      trigger={
        project ? (
          <Button size="sm" variant="outline">
            重新绑定
          </Button>
        ) : undefined
      }
      onSave={async (d) => {
        if (!d.get("binding") || !d.get("client_id"))
          throw Error("请选择客户端并测试项目目录，或选择 Git 仓库");
        const source = JSON.parse(String(d.get("binding")));
        await api(project ? `projects/${project.id}/bind` : "projects", {
          name: project?.name || d.get("name"),
          team: !project && d.get("model_id") ? agentPolicy(d) : undefined,
          client_id: Number(d.get("client_id")),
          source_type: source.type,
          source: source.name,
          branch: source.branch,
          check_id: source.check_id,
        });
        refresh();
      }}
    >
      {!project && (
        <Field label="项目名称">
          <Input name="name" placeholder="例如：订单服务" required />
        </Field>
      )}
      <BindingFields project={project} />
      {!project && <TeamFields state={state} />}
    </Form>
  );
}
export function NewModel({
  refresh,
  secondary,
}: {
  refresh: Refresh;
  secondary?: boolean;
}) {
  return (
    <Form
      title="新建模型"
      wide
      submit="保存模型"
      trigger={
        secondary ? (
          <Button variant="outline">
            <Plus />
            新建模型
          </Button>
        ) : undefined
      }
      description="从服务导入模型，或手动填写 ID。拉取列表不会发起生成请求。"
      onSave={async (d) => {
        const model = String(d.get("model") || "").trim();
        if (!model) throw Error("请选择或填写模型 ID");
        await api("models", {
          ...readParameters(d),
          model,
          name: String(d.get("name") || "").trim() || model,
          protocol: d.get("protocol"),
          endpoint: String(d.get("endpoint")).trim(),
          key: String(d.get("key")).trim(),
        });
        refresh();
      }}
    >
      <ModelFields />
    </Form>
  );
}
export function Models({ state, refresh }: Props) {
  const paged = usePagination(state.models, 20, "models");
  return (
    <Panel title="模型连接" action={<NewModel refresh={refresh} />}>
      {!state.models.length && (
        <Empty>添加模型后即可为每个任务选择推理服务</Empty>
      )}
      {paged.rows.map((m) => (
        <Item variant="outline" key={m.id}>
          <ItemMedia variant="icon">
            <Box />
          </ItemMedia>
          <ItemContent className="min-w-40 wrap-anywhere">
            <ItemTitle>
              {m.name} · {m.model}
            </ItemTitle>
            <ItemDescription className="line-clamp-none">
              {m.endpoint} · {m.protocol} · {m.effort} ·{" "}
              {m.stream ? "流式" : "非流式"}
              {m.protocol === "responses" &&
                (m.continuation ? " · ID 续接" : " · 完整历史")}
              {" · 输出 "}
              {m.max_output_tokens.toLocaleString()}
              {" · 上下文 "}
              {m.max_context_tokens
                ? m.max_context_tokens.toLocaleString()
                : "未知"}
            </ItemDescription>
          </ItemContent>
          <ItemActions className="flex-wrap">
            <Form
              title="模型参数"
              description={`${m.name} · ${m.model}。修改用于下次启动的任务。`}
              trigger={
                <Button size="sm" variant="outline">
                  <Settings2 />
                  参数
                </Button>
              }
              onSave={async (d) => {
                await api(`models/${m.id}/parameters`, readParameters(d));
                refresh();
              }}
            >
              <ModelFields saved={m} />
            </Form>
            <Badge variant={m.ready ? "secondary" : "outline"}>
              {m.ready ? "已配置" : "缺少密钥"}
            </Badge>
            <Form
              title="更新密钥"
              description={`${m.name} · 新密钥明文保存在服务端 SQLite 中，重启后仍生效。`}
              trigger={
                <Button variant="outline" size="sm">
                  <KeyRound />
                  密钥
                </Button>
              }
              onSave={async (d) => {
                await api(`models/${m.id}/key`, Object.fromEntries(d));
                refresh();
              }}
            >
              <Field label="API Key">
                <Input type="password" name="key" required autoComplete="off" />
              </Field>
            </Form>
            <Form
              title="删除模型"
              description={`${m.name} · ${m.model}。已有任务使用过的模型不能删除；删除后相关项目需要重新选择模型。`}
              submit="确认删除"
              trigger={
                <Button variant="outline" size="sm">
                  <Trash2 />
                  删除
                </Button>
              }
              onSave={async () => {
                await api("models/delete", { id: m.id, confirm: true });
                refresh();
              }}
            >
              <p className="text-sm text-muted-foreground">
                确认删除 {m.name}？此操作不可撤销。
              </p>
            </Form>
          </ItemActions>
        </Item>
      ))}
      <Pagination
        page={paged.page}
        pages={paged.pages}
        total={paged.total}
        pageSize={paged.pageSize}
        onPage={paged.setPage}
      />
    </Panel>
  );
}
export function NewTask({
  state,
  select,
  pid,
  again,
}: {
  state: State;
  select: (id: number) => void;
  pid?: number;
  again?: Task;
}) {
  const [projectID, choose] = useState(
    again?.project_id || pid || state.projects.find((p) => p.online)?.id || 0,
  );
  const selected = state.projects.find((p) => p.id === projectID);
  const [requested, set] = useState(again?.kind || "snapshot");
  const kind = selected?.source_type === "local" ? "snapshot" : requested;
  const [module, pick] = useState("review");
  const { data: promptVersions } = useData<Prompt[]>("prompts", 0, 5000);
  const [prompt, setPrompt] = useState("");
  const [promptEdited, setPromptEdited] = useState(false);
  useEffect(() => {
    if (!promptEdited && promptVersions?.length) {
      const p = promptVersions.find((x) => (x.scope || "code") === "code");
      if (p) setPrompt(p.body);
    }
  }, [promptVersions, promptEdited]);
  return (
    <Form
      title="新建扫描任务"
      description={
        (again
          ? "这是独立的新任务，会分配新的主 Agent，不继承原会话和订阅。如需重试原任务，请返回点「继续运行」。"
          : "") +
        "源码保留在客户端，Agent 按需读取。Python 在客户端以当前用户权限执行，无沙箱；请确认信任模型与工作台。启动前请确认任务提示词。"
      }
      submit="确认提示词并启动"
      trigger={
        again ? (
          <Button variant="outline" size="sm">
            另建任务
          </Button>
        ) : undefined
      }
      onSave={async (d) => {
        if (!selected?.online) throw Error("请先上线项目绑定的客户端");
        if (!selected.model_id)
          throw Error("请先在项目的 Agent 配置中选择主模型");
        if (!d.has("confirm_prompt")) throw Error("请先确认提示词后再启动扫描");
        const promptText = String(d.get("prompt") || "").trim();
        if (!promptText) throw Error("任务提示词不能为空");
        const res = await api<{ id: number }>("tasks", {
          ...numbers(d),
          project_id: Number(d.get("project_id")),
          module,
          kind,
          sha: d.get("sha") || "",
          prompt: promptText,
          infinite: d.has("infinite"),
        });
        select(res.id);
      }}
    >
      <Field label="项目">
        <Choice
          label="项目"
          name="project_id"
          placeholder="请选择在线项目"
          required
          value={projectID ? String(projectID) : ""}
          onValueChange={(v) => choose(Number(v))}
          options={state.projects.map((p) => [
            String(p.id),
            `${p.name} · ${p.client_name || "未绑定"}${p.online ? "" : "（离线）"}`,
            !p.online,
          ])}
        />
      </Field>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label="模块">
          <Choice
            label="模块"
            value={module}
            onValueChange={(v) => {
              pick(v);
              set(Object.keys(state.modules[v].kinds)[0]);
            }}
            options={Object.entries(state.modules).map(([k, m]) => [k, m.name])}
          />
        </Field>
        <Field label="扫描类型">
          <Choice
            label="扫描类型"
            value={kind}
            onValueChange={set}
            options={Object.entries(state.modules[module].kinds).filter(
              ([k]) => k === "snapshot" || selected?.source_type === "git",
            )}
          />
        </Field>
      </div>
      {kind === "commit" && (
        <Field label="Commit SHA">
          <Input
            name="sha"
            pattern="[0-9a-f]{40}"
            defaultValue={again?.sha}
            placeholder="完整的 40 位提交 SHA"
            required
          />
        </Field>
      )}
      {selected && <TeamSummary p={selected} state={state} />}
      <BudgetFields
        key={projectID}
        budget={again?.project_id === projectID ? again : selected}
      />
      <FormField orientation="horizontal">
        <Checkbox
          name="infinite"
          id="task-infinite"
          defaultChecked={!!again?.infinite}
        />
        <FieldLabel htmlFor="task-infinite">
          无限模式（不自动结束，持续审计直到系统预算耗尽或人工停止）
        </FieldLabel>
      </FormField>
      <FieldDescription>
        默认关闭：主 Agent 提交报告或输出最终总结后任务即结束。开启后会切换提示词，要求主 Agent
        不能自行结束并尽可能持续审计，只有预算耗尽或人工停止才结束。
      </FieldDescription>
      <Field label="任务提示词（默认使用系统设置的代码审计提示词，可自定义）">
        <Textarea
          name="prompt"
          required
          rows={12}
          value={prompt}
          onChange={(e) => {
            setPromptEdited(true);
            setPrompt(e.target.value);
          }}
        />
      </Field>
      <FormField orientation="horizontal">
        <Checkbox name="confirm_prompt" id="confirm-prompt" />
        <FieldLabel htmlFor="confirm-prompt">我已确认提示词，启动扫描</FieldLabel>
      </FormField>
    </Form>
  );
}
function TeamSummary({ p, state }: { p: Project; state: State }) {
  return (
    <FieldDescription className="wrap-anywhere">
      {p.model_id
        ? `主模型：${state.models.find((m) => m.id === p.model_id)?.name} · 最多 ${p.agents} 个 Agent（含主 Agent） · 子模型 ${p.agent_models.length} 个`
        : "请先在项目的 Agent 配置中选择主模型"}
    </FieldDescription>
  );
}
function PullLatest({
  p,
  refresh,
}: Props & { p: Project; refresh: Refresh }) {
  const [busy, setBusy] = useState(false),
    [error, setError] = useState("");
  return (
    <div className="flex flex-col items-end gap-1">
      <Button
        size="sm"
        variant="outline"
        disabled={busy || !p.online || !p.model_id}
        onClick={async () => {
          setBusy(true);
          setError("");
          try {
            await api(`projects/${p.id}/pull`, {});
            refresh();
          } catch (e) {
            setError(e instanceof Error ? e.message : "拉取最新失败");
          } finally {
            setBusy(false);
          }
        }}
      >
        <RefreshCw />
        {busy ? "拉取中…" : "立即更新分支并扫描"}
      </Button>
      {error && <Failure>{error}</Failure>}
    </div>
  );
}
function Automation({ p, state, refresh }: Props & { p: Project }) {
  const [key, setKey] = useState("");
  const url = `${location.origin}/api/ci/${p.id}`;
  const sample = `curl -fsS -X POST '${url}' \\\n  -H "Authorization: Bearer $REVIEW_TOKEN" \\\n  -H 'Content-Type: application/json' \\\n  -d "{\\"sha\\":\\"$GITHUB_SHA\\"}"`;
  return (
    <div>
      <div className="flex flex-wrap gap-2">
        <Form
          title="自动扫描与定时任务"
          description={`${p.name} · 自动扫描逐个提交入队并按项目和提交去重；定时任务按间隔创建完整快照审计，可自动更新分支。`}
          trigger={
            <Button variant="outline" size="sm">
              <Settings2 />
              自动扫描
            </Button>
          }
          onSave={async (d) => {
            await api(`projects/${p.id}/automation`, {
              ...numbers(d),
              interval: Number(d.get("interval") || 0),
              schedule: Number(d.get("schedule") || 0),
              auto_update: d.has("auto_update"),
              infinite: d.has("infinite"),
              reset: d.has("reset"),
              disableCI: d.has("disableCI"),
            });
            setKey("");
            refresh();
          }}
        >
          <TeamSummary p={p} state={state} />
          <BudgetFields budget={p} />
          {p.source_type === "git" && (
            <Field label="提交轮询间隔（分钟，0 关闭）">
              <Input
                name="interval"
                type="number"
                min={0}
                max={43200}
                defaultValue={p.interval}
                required
              />
            </Field>
          )}
          <Field label="定时任务间隔（分钟，0 关闭定时快照审计）">
            <Input
              name="schedule"
              type="number"
              min={0}
              max={43200}
              defaultValue={p.schedule_minutes}
              required
            />
          </Field>
          {p.source_type === "git" && (
            <FormField orientation="horizontal">
              <Checkbox
                name="auto_update"
                id={`auto-update-${p.id}`}
                defaultChecked={!!p.auto_update}
              />
              <FieldLabel htmlFor={`auto-update-${p.id}`}>
                自动更新分支（定时任务自动拉取指定分支最新提交后扫描）
              </FieldLabel>
            </FormField>
          )}
          <FormField orientation="horizontal">
            <Checkbox
              name="infinite"
              id={`project-infinite-${p.id}`}
              defaultChecked={!!p.infinite}
            />
            <FieldLabel htmlFor={`project-infinite-${p.id}`}>
              无限模式（定时任务与 CI 任务不自动结束，持续审计直到预算或人工停止）
            </FieldLabel>
          </FormField>
          {p.source_type === "git" && (
            <FormField orientation="horizontal">
              <Checkbox name="reset" id="reset" />
              <FieldLabel htmlFor="reset">重置同步起点至最新提交</FieldLabel>
            </FormField>
          )}
          {!!p.ci && (
            <FormField orientation="horizontal">
              <Checkbox name="disableCI" id="disableCI" />
              <FieldLabel htmlFor="disableCI">撤销当前 CI 令牌</FieldLabel>
            </FormField>
          )}
        </Form>
        {p.source_type === "git" && !!p.model_id && (
          <Form
            title="CI 接入"
            description="仅支持本机自托管 Runner。请把令牌保存为 CI Secret，项目令牌仅能提交 SHA，重置后旧令牌失效。"
            submit={p.ci ? "重置令牌" : "生成令牌"}
            trigger={
              <Button size="sm" variant="outline">
                <Braces />
                CI
              </Button>
            }
            onSave={async () => {
              const v = await api<{ key: string }>(`projects/${p.id}/key`, {});
              setKey(v.key);
              refresh();
            }}
          >
            <Field label="触发请求">
              <Textarea readOnly value={sample} className="font-mono" />
            </Field>
            <FieldDescription>
              内部 Git 请将 GITHUB_SHA
              替换为当前提交变量。令牌在保存后显示一次。
            </FieldDescription>
          </Form>
        )}
      </div>
      {key && (
        <Alert className="mt-3 max-w-sm">
          <AlertTitle>CI 令牌 · 仅显示一次</AlertTitle>
          <AlertDescription>
            <Input
              aria-label="CI 令牌"
              readOnly
              value={key}
              onFocus={(e) => e.target.select()}
            />
            <ItemActions>
              <Action run={() => navigator.clipboard.writeText(key)}>
                <Clipboard />
                复制
              </Action>
              <Button variant="ghost" size="sm" onClick={() => setKey("")}>
                隐藏
              </Button>
            </ItemActions>
          </AlertDescription>
        </Alert>
      )}
    </div>
  );
}
export function Projects({
  state,
  refresh,
  open,
}: Props & { open: (id: number, view: string) => void }) {
  const paged = usePagination(state.projects, 20, "projects");
  const selection = useSelection(
    "projects",
    state.projects.filter((p) => !p.busy).map((p) => p.id),
    refresh,
  );
  return (
    <Panel
      title={`全部项目 · ${state.projects.length}`}
      action={
        <>
          {selection.actions}
          <NewProject state={state} refresh={refresh} />
        </>
      }
    >
      {selection.error}
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead className="w-10">{selection.header}</TableHead>
            <TableHead>项目 / 来源</TableHead>
            <TableHead>客户端</TableHead>
            <TableHead>主模型 / Agent</TableHead>
            <TableHead>扫描任务</TableHead>
            <TableHead>协作与记录</TableHead>
            <TableHead className="text-right">操作</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {!state.projects.length && (
            <TableRow>
              <TableCell colSpan={7}>
                <Empty>选择在线客户端，填写本地目录或由服务端填写 Git 仓库与扫描分支。</Empty>
              </TableCell>
            </TableRow>
          )}
          {paged.rows.map((p) => (
            <TableRow
              key={p.id}
              data-state={selection.chosen.has(p.id) ? "selected" : undefined}
            >
              <TableCell>{selection.checkbox(p.id, !!p.busy)}</TableCell>
              <TableCell className="max-w-80 whitespace-normal wrap-anywhere">
                <Button
                  variant="link"
                  className="h-auto max-w-full whitespace-normal p-0"
                  onClick={() => open(p.id, "tasks")}
                >
                  #{p.id} · {p.name}
                </Button>
                <FieldDescription>
                  {p.source_type === "git" ? `Git · ${p.branch}` : "本地目录"} ·{" "}
                  {p.source}
                </FieldDescription>
                {p.sync_error && <Failure>{p.sync_error}</Failure>}
              </TableCell>
              <TableCell>
                {p.client_name || "待绑定"}
                <FieldDescription>
                  {p.online ? "在线" : "离线"}
                </FieldDescription>
              </TableCell>
              <TableCell>
                {state.models.find((m) => m.id === p.model_id)?.name ||
                  "未配置"}
                <FieldDescription>
                  上限 {p.agents} · 子模型 {p.agent_models.length}
                </FieldDescription>
              </TableCell>
              <TableCell>
                <Button
                  size="sm"
                  className="px-0"
                  variant="link"
                  onClick={() => open(p.id, "tasks")}
                >
                  {p.total} 个任务
                </Button>
                {!!p.busy && <Badge variant="secondary">执行中或排队中</Badge>}
                <FieldDescription>
                  {p.source_type === "git"
                    ? `提交轮询 ${p.interval ? `每 ${p.interval} 分钟` : "未开启"} · CI ${p.ci ? "开启" : "关闭"}`
                    : "本地目录"}
                  {p.schedule_minutes
                    ? ` · 定时任务每 ${p.schedule_minutes} 分钟`
                    : " · 定时任务未开启"}
                  {p.source_type === "git" && p.auto_update
                    ? " · 自动更新分支"
                    : ""}
                  {!!p.infinite ? " · 无限模式" : ""}
                  {p.source_type === "git" && p.cursor
                    ? ` · ${p.cursor.slice(0, 8)}`
                    : ""}
                </FieldDescription>
                {p.schedule_error && <Failure>{p.schedule_error}</Failure>}
              </TableCell>
              <TableCell>
                <div className="flex gap-2">
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => open(p.id, "forum")}
                  >
                    项目论坛
                  </Button>
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => open(p.id, "findings")}
                  >
                    {p.unresolved} 个待处理漏洞
                  </Button>
                </div>
              </TableCell>
              <TableCell>
                 <div className="flex items-center justify-end gap-2">
                   <TeamSettings p={p} state={state} refresh={refresh} />
                   <NewProject state={state} refresh={refresh} project={p} />
                   {p.source_type === "git" && (
                     <PullLatest state={state} refresh={refresh} p={p} />
                   )}
                  {!!p.model_id ? (
                    <Automation state={state} refresh={refresh} p={p} />
                  ) : (
                    <Button size="sm" variant="outline" disabled>
                      自动扫描与定时任务
                    </Button>
                  )}
                </div>
              </TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
      <Pagination
        page={paged.page}
        pages={paged.pages}
        total={paged.total}
        pageSize={paged.pageSize}
        onPage={paged.setPage}
      />
    </Panel>
  );
}
export function Prompts({
  revision,
  refresh,
}: {
  revision: number;
  refresh: Refresh;
}) {
  const { data, error } = useData<Prompt[]>("prompts", revision);
  const [scope, setScope] = useState("code");
  const [pick, set] = useState(0);
  if (!data) return <Loading error={error} />;
  const versions = data.filter((p) => (p.scope || "code") === scope);
  const current = versions[0],
    v = versions.find((i) => i.id === pick) || current;
  return (
    <Panel
      title="提示词版本"
      action={
        <div className="flex flex-wrap items-center justify-end gap-2">
          <Choice
            label="提示词类型"
            className="max-w-full"
            value={scope}
            onValueChange={(val) => {
              setScope(val);
              set(0);
            }}
            options={[
              ["code", "代码审计提示词"],
              ["guardian", "内网扫描提示词"],
            ]}
          />
          {current && (
            <Choice
              label="提示词版本"
              className="max-w-full"
              value={String(v.id)}
              onValueChange={(val) => set(Number(val))}
              options={versions.map((p) => [
                String(p.id),
                `v${p.id} · ${p.origin}${p === current ? "（当前）" : ""}`,
              ])}
            />
          )}
        </div>
      }
    >
      {!current ? (
        <Loading error="当前类型暂无提示词" />
      ) : (
        <div className="grid min-w-0 gap-4">
          <FieldDescription>
            代码审计提示词用于项目扫描任务，内网扫描提示词用于内网评估任务；两套提示词分别保存版本。
            首次分别从 prompts/system.md 和 prompts/guardian.md
            导入。旧版模板保留原文；修改仅影响新任务，不回写文件。
          </FieldDescription>
          <PromptForm
            key={`${scope}/${v.id}/${current.id}`}
            value={v}
            current={current}
            saved={() => {
              set(0);
              refresh();
            }}
          />
        </div>
      )}
    </Panel>
  );
}
function PromptForm({
  value,
  current,
  saved,
}: {
  value: Prompt;
  current: Prompt;
  saved: Refresh;
}) {
  const [body, set] = useState(value.body);
  return (
    <>
      <Textarea
        aria-label="系统提示词"
        className="min-h-80 max-h-[54vh] font-mono leading-6"
        value={body}
        onChange={(e) => set(e.target.value)}
      />
      <FieldDescription>
        提示词只补充任务目标和工作方式；内置安全边界、工具协议与权限限制始终生效。内网扫描提示词与代码审计提示词分别保存版本；内网资产、终端发现、记忆和论坛均与代码审计隔离。
      </FieldDescription>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <Badge variant="outline">
          v{value.id} · {time(value.created)}
        </Badge>
        <Action
          run={async () => {
            await api("prompts", {
              body,
              base: current.id,
              scope: current.scope || "code",
            });
            saved();
          }}
        >
          保存为新版本
        </Action>
      </div>
    </>
  );
}
