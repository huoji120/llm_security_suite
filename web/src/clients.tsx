import { useEffect, useRef, useState } from "react";
import {
  Clipboard,
  Check,
  KeyRound,
  Monitor,
  Settings2,
  Unplug,
  Folder,
  FolderPlus,
  Layers3,
  Eye,
  EyeOff,
  Dices,
} from "lucide-react";
import { ScrollArea } from "@/components/ui/scroll-area";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogDescription,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Field as FormField,
  FieldLabel,
  FieldDescription,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  Item,
  ItemContent,
  ItemTitle,
  ItemDescription,
  ItemMedia,
  ItemActions,
} from "@/components/ui/item";
import { Textarea } from "@/components/ui/textarea";
import { api, time, type Project } from "./api";
import {
  Action,
  Choice,
  Empty,
  Failure,
  Field,
  Form,
  Loading,
  Pagination,
  Panel,
  useData,
  usePagination,
  type Refresh,
} from "./common";

type Source = { name: string; type: string; branch: string };
type Client = {
  id: number;
  name: string;
  enabled: number;
  online: number;
  needs_pairing: number;
  directory_api: number;
  remote_api: number;
  conversation_api: number;
  password_saved: number;
  pair_version: number;
  platform: string;
  last_seen: number;
  group_name: string;
  note: string;
  current_task: number | null;
  catalog: Source[];
};
const platforms: Record<string, string> = {
  windows: "Windows",
  linux: "Linux",
  darwin: "macOS",
};
function DirectoryField({
  client,
  initial,
}: {
  client?: Client;
  initial: string;
}) {
  const [path, setPath] = useState(initial);
  const [tested, setTested] = useState<{ path: string; check_id: string }>();
  const [busy, wait] = useState(false),
    [error, fail] = useState("");
  const current = useRef<AbortController | null>(null);
  useEffect(() => () => current.current?.abort(), []);
  async function check() {
    if (!client || busy) return;
    const abort = new AbortController();
    current.current = abort;
    setTested(undefined);
    fail("");
    wait(true);
    try {
      const v = await api<{ path: string; check_id: string }>(
        `clients/${client.id}/test-directory`,
        { path: path.trim() },
        abort.signal,
      );
      if (!abort.signal.aborted) setTested(v);
    } catch (e) {
      if (!abort.signal.aborted)
        fail(e instanceof Error ? e.message : "目录测试失败");
    } finally {
      if (!abort.signal.aborted) wait(false);
    }
  }
  return (
    <FormField className="min-w-0 gap-2">
      <FieldLabel htmlFor="project-directory">项目目录</FieldLabel>
      <div className="flex min-w-0 gap-2">
        <Input
          id="project-directory"
          required
          value={path}
          readOnly={busy}
          className="min-w-0 flex-1"
          placeholder={
            client?.platform === "windows"
              ? "D:\\projects\\demo"
              : "/home/dev/projects/demo"
          }
          onChange={(e) => {
            setPath(e.target.value);
            setTested(undefined);
            fail("");
          }}
        />
        <Button
          type="button"
          variant="outline"
          disabled={!path.trim() || !client?.directory_api || busy}
          onClick={check}
        >
          {busy ? "测试中…" : "测试目录"}
        </Button>
      </div>
      <FieldDescription
        role="status"
        className={
          error ? "text-destructive" : tested ? "text-primary" : undefined
        }
      >
        {error ||
          (!client
            ? "请先选择在线客户端"
            : !client.directory_api
              ? "请更新并重启客户端以支持目录测试。"
              : tested
                ? "目录存在，可以保存。"
                : busy
                  ? "正在等待客户端检查…"
                  : "填写客户端上的绝对目录，测试时不读取源码。")}
      </FieldDescription>
      {tested && (
        <input
          type="hidden"
          name="binding"
          value={JSON.stringify({
            type: "local",
            name: tested.path,
            branch: "",
            check_id: tested.check_id,
          })}
        />
      )}
    </FormField>
  );
}
export function BindingFields({ project }: { project?: Project }) {
  const { data, error } = useData<Client[]>("clients", 0, 5000);
  const [type, setType] = useState<string>(project?.source_type || "local"),
    [chosen, choose] = useState(
      project?.client_id ? String(project.client_id) : "",
    ),
    [gitSource, setGitSource] = useState(
      project?.source_type === "git" ? project.source : "",
    ),
    [gitBranch, setGitBranch] = useState(
      project?.source_type === "git" ? project.branch : "main",
    );
  if (!data) return <Loading error={error} />;
  const online = data.filter((c) => c.online);
  const selected =
    online.find((c) => String(c.id) === chosen) ||
    (!chosen ? online[0] : undefined);
  return (
    <>
      <Field label="项目类型">
        <Choice
          label="项目类型"
          value={type}
          onValueChange={setType}
          options={[
            ["git", "Git 项目"],
            ["local", "本地文件项目"],
          ]}
        />
      </Field>
      <Field label="审查客户端">
        <Choice
          label="审查客户端"
          name="client_id"
          required
          value={selected ? String(selected.id) : ""}
          onValueChange={choose}
          placeholder="请先在客户端管理中上线客户端"
          options={online.map((c) => [
            String(c.id),
            `${c.group_name} / ${c.name} · ${platforms[c.platform]} #${c.id}`,
          ])}
        />
      </Field>
      {type === "local" ? (
        <DirectoryField
          key={selected?.id ?? 0}
          client={selected}
          initial={
            project?.directory && selected?.id === project.client_id
              ? project.source
              : ""
          }
        />
      ) : (
        <>
          <Field label="Git 仓库地址">
            <Input
              name="git_source"
              required
              value={gitSource}
              onChange={(e) => setGitSource(e.target.value)}
              placeholder="https://git.example.org/team/project.git 或客户端本机仓库目录"
            />
          </Field>
          <Field label="扫描指定分支">
            <Input
              name="git_branch"
              required
              value={gitBranch}
              onChange={(e) => setGitBranch(e.target.value)}
              placeholder="例如 main 或 release/1.0"
            />
          </Field>
          <FieldDescription>
            仓库与扫描分支由服务端指定，客户端自动拉取到本地缓存目录后扫描，无需在客户端命令行配置 -git。
          </FieldDescription>
          <input
            type="hidden"
            name="binding"
            value={JSON.stringify({
              type: "git",
              name: gitSource.trim(),
              branch: gitBranch.trim(),
              check_id: "",
            })}
          />
        </>
      )}
    </>
  );
}
function CopyPassword({
  password,
  compact = false,
}: {
  password: string;
  compact?: boolean;
}) {
  const [state, set] = useState<"idle" | "copied" | "failed">("idle");
  useEffect(() => {
    if (state === "idle") return;
    const timer = window.setTimeout(() => set("idle"), 2000);
    return () => window.clearTimeout(timer);
  }, [state]);
  const label =
    state === "copied"
      ? "已复制"
      : state === "failed"
        ? "复制失败，请手动选择"
        : "复制密码";
  return (
    <Button
      type="button"
      variant="outline"
      size={compact && state !== "failed" ? "icon" : "default"}
      title={label}
      aria-label={label}
      disabled={!password}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(password);
          set("copied");
        } catch {
          set("failed");
        }
      }}
    >
      {state === "copied" ? <Check /> : <Clipboard />}
      {(!compact || state === "failed") && label}
    </Button>
  );
}
function PasswordValue({ password }: { password: string }) {
  const [visible, show] = useState(false);
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-2">
      <Input
        aria-label="已保存的连接密码"
        className="min-w-32 flex-1 font-mono"
        readOnly
        type={visible ? "text" : "password"}
        value={password}
        onFocus={(e) => e.target.select()}
      />
      <Button
        variant="outline"
        type="button"
        size="icon"
        title={visible ? "隐藏密码" : "显示密码"}
        aria-label={visible ? "隐藏密码" : "显示密码"}
        onClick={() => show(!visible)}
      >
        {visible ? <EyeOff /> : <Eye />}
      </Button>
      <CopyPassword password={password} />
    </div>
  );
}
function ClientPassword({
  client,
  refresh,
}: {
  client: Client;
  refresh: Refresh;
}) {
  const [open, toggle] = useState(false);
  const [password, setPassword] = useState(""),
    [error, fail] = useState("");
  const path = `clients/${client.id}/password`;
  useEffect(() => {
    if (!open || !client.password_saved) return;
    const ctrl = new AbortController();
    api<{ password: string }>(path, {}, ctrl.signal)
      .then((v) => {
        if (!ctrl.signal.aborted) setPassword(v.password);
      })
      .catch((e) => {
        if (!ctrl.signal.aborted) fail(String(e));
      });
    return () => ctrl.abort();
  }, [open, path, client.password_saved]);
  if (!client.password_saved || error)
    return (
      <Form
        title="补录密码"
        description="输入当前连接密码，验证通过后加密保存，不会断开客户端。若忘记原密码，请重新配对。"
        submit="验证并保存"
        trigger={
          <Button variant="outline" size="sm">
            <KeyRound />
            补录密码
          </Button>
        }
        onSave={async (d) => {
          await api(path, { password: d.get("password") });
          fail("");
          refresh();
        }}
      >
        {error && <Failure>{error}</Failure>}
        <Field label="原连接密码">
          <ConnectionPassword allowGenerate={false} />
        </Field>
      </Form>
    );
  return (
    <Dialog
      open={open}
      onOpenChange={(v) => {
        toggle(v);
        if (!v) setPassword("");
      }}
    >
      <DialogTrigger asChild>
        <Button variant="outline" size="sm">
          <KeyRound />
          查看密码
        </Button>
      </DialogTrigger>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>连接密码</DialogTitle>
          <DialogDescription>
            {client.name || `客户端 #${client.id}`} ·
            可直接复制密码，关闭后重新隐藏。
          </DialogDescription>
        </DialogHeader>
        {password ? <PasswordValue password={password} /> : <Loading />}
      </DialogContent>
    </Dialog>
  );
}
function ConnectionPassword({
  id,
  allowGenerate = true,
}: {
  id?: string;
  allowGenerate?: boolean;
}) {
  const [password, setPassword] = useState(""),
    [visible, show] = useState(false);
  function generate() {
    const bytes = crypto.getRandomValues(new Uint8Array(18));
    setPassword(
      btoa(String.fromCharCode(...bytes))
        .replaceAll("+", "-")
        .replaceAll("/", "_"),
    );
  }
  return (
    <div className="flex min-w-0 flex-wrap gap-2">
      <Input
        id={id}
        className="min-w-24 flex-1"
        name="password"
        type={visible ? "text" : "password"}
        minLength={8}
        autoComplete="new-password"
        required
        placeholder="至少 8 位"
        value={password}
        onChange={(e) => setPassword(e.target.value)}
      />
      <Button
        type="button"
        size="icon"
        variant="outline"
        aria-label={visible ? "隐藏密码" : "显示密码"}
        onClick={() => show(!visible)}
      >
        {visible ? <EyeOff /> : <Eye />}
      </Button>
      <CopyPassword password={password} compact />
      {allowGenerate && (
        <Button type="button" variant="outline" onClick={generate}>
          <Dices />
          生成密码
        </Button>
      )}
    </div>
  );
}
function GroupFields({
  client,
  groups,
  current,
}: {
  client?: Client;
  groups: string[];
  current?: string;
}) {
  return (
    <>
      <Field label="分组">
        <Choice
          name="group"
          label="分组"
          className="w-full min-w-0"
          required
          defaultValue={client?.group_name || current || "未分组"}
          options={groups.map((g) => [g, g])}
        />
      </Field>
      <Field label="备注">
        <Textarea
          name="note"
          defaultValue={client?.note}
          placeholder="设备用途或负责人"
        />
      </Field>
    </>
  );
}
function psQuote(text: string) {
  return "'" + text.replaceAll("'", "''") + "'";
}
export default function Clients({
  revision,
  refresh,
}: {
  revision: number;
  refresh: Refresh;
}) {
  const { data, error } = useData<Client[]>("clients", revision, 5000);
  const { data: directory, error: groupError } = useData<{
    groups: { name: string }[];
  }>("client-groups", revision, 5000);
  const [group, pick] = useState(""),
    [config, setConfig] = useState<{ command: string; password: string }>(),
    [q, search] = useState("");
  const clients = data ?? [];
  const members = group ? clients.filter((c) => c.group_name === group) : clients;
  const keyword = q.trim().toLowerCase();
  const filtered = keyword ? members.filter((c) =>
    `${c.name} ${c.note} ${platforms[c.platform] || ""} #${c.id}`
      .toLowerCase()
      .includes(keyword),
  ) : members;
  const paged = usePagination(filtered, 20, `${group}:${q}`);
  if (!data || !directory) return <Loading error={error || groupError} />;
  const counts = new Map(directory.groups.map((g) => [g.name, 0]));
  for (const c of data)
    counts.set(c.group_name, (counts.get(c.group_name) || 0) + 1);
  if (group && !counts.has(group)) counts.set(group, 0);
  const groups = Array.from(counts.keys());
  function pair(client?: Client) {
    return (
      <Form
        title={client ? "重新配对" : "添加客户端"}
        description={
          client
            ? "重新配对将停止该设备的任务，旧密码和 AES 密钥立即失效。"
            : "为设备设置独立密码。配对后用命令行启动，无需配置文件。"
        }
        trigger={
          client ? (
            <Button size="sm" variant="outline">
              <KeyRound />
              重新配对
            </Button>
          ) : undefined
        }
        submit="生成启动命令"
        onSave={async (d) => {
          const address = new URL(String(d.get("serverAddress")));
          if (
            !["http:", "https:"].includes(address.protocol) ||
            address.username ||
            address.password ||
            address.search ||
            address.hash ||
            address.pathname !== "/"
          )
            throw Error("只填写 HTTP 或 HTTPS 服务地址和端口");
          d.delete("serverAddress");
          await api(client ? `clients/${client.id}` : "clients", {
            ...Object.fromEntries(d),
            action: "pair",
          });
          const password = String(d.get("password"));
          setConfig({
            password,
            command: `.\\review-client.exe -server ${psQuote(address.origin)} -password ${psQuote(password)}`,
          });
          refresh();
        }}
      >
        {!client && <GroupFields groups={groups} current={group} />}
        <Field label="服务端 IP / 地址">
          <Input
            name="serverAddress"
            required
            type="url"
            defaultValue={location.origin}
          />
        </Field>
        <Field label="连接密码">
          <ConnectionPassword />
        </Field>
        <FieldDescription>
          支持 HTTP 和
          HTTPS。跨机器请填独立客户端端口，建议使用生成的强密码。HTTP
          不验证服务器证书。
        </FieldDescription>
      </Form>
    );
  }
  return (
    <>
      {config && (
        <Alert>
          <Clipboard />
          <AlertTitle>PowerShell 启动命令</AlertTitle>
          <AlertDescription className="min-w-0">
            <FieldDescription>
              密码已加密保存。启动命令可能留在终端历史和进程列表中。本地项目直接在网页填写目录；远程客户端请从项目所在的工作区启动。
            </FieldDescription>
            <PasswordValue password={config.password} />
            <ItemActions>
              <Action run={() => navigator.clipboard.writeText(config.command)}>
                <Clipboard />
                复制启动命令
              </Action>
              <Button
                size="sm"
                variant="outline"
                onClick={() => setConfig(undefined)}
              >
                关闭
              </Button>
            </ItemActions>
          </AlertDescription>
        </Alert>
      )}
      <div className="grid min-w-0 grid-cols-1 items-start gap-5 lg:grid-cols-[16rem_minmax(0,1fr)]">
        <Panel
          title="客户端分组"
          action={
            <Form
              title="新建分组"
              description="创建后可直接添加客户端，也可将已有客户端移入此组。"
              submit="创建分组"
              trigger={
                <Button variant="outline" size="sm">
                  <FolderPlus />
                  新建分组
                </Button>
              }
              onSave={async (d) => {
                const added = await api<{ name: string }>("client-groups", {
                  name: String(d.get("name")),
                });
                pick(added.name);
                search("");
                refresh();
              }}
            >
              <Field label="分组名称">
                <Input
                  name="name"
                  required
                  maxLength={120}
                  placeholder="例如：研发一组"
                />
              </Field>
            </Form>
          }
        >
          <div className="hidden min-w-0 lg:block">
            <ScrollArea className="[&_[data-slot=scroll-area-viewport]]:max-h-[max(10rem,calc(100dvh-19rem))] [&_[data-slot=scroll-area-viewport]>div]:!block">
              <nav
                aria-label="分组筛选"
                className="grid grid-cols-1 gap-1 pr-1"
              >
                {["", ...groups].map((g) => (
                  <Button
                    key={g}
                    type="button"
                    variant={group === g ? "secondary" : "ghost"}
                    aria-pressed={group === g}
                    title={g || "全部分组"}
                    className="w-full min-w-0 justify-start px-2 aria-pressed:text-primary"
                    onClick={() => pick(g)}
                  >
                    {g ? <Folder /> : <Layers3 />}
                    <span className="min-w-0 flex-1 truncate text-left">
                      {g || "全部分组"}
                    </span>
                    <Badge variant="outline" className="tabular-nums">
                      {g ? counts.get(g) : data.length}
                    </Badge>
                  </Button>
                ))}
              </nav>
            </ScrollArea>
          </div>
          <div className="min-w-0 lg:hidden">
            <Choice
              label="分组筛选"
              className="w-full min-w-0"
              value={group ? "g:" + group : "*"}
              onValueChange={(v) => pick(v === "*" ? "" : v.slice(2))}
              options={[
                ["*", `全部分组 (${data.length})`],
                ...groups.map(
                  (g) => ["g:" + g, `${g} (${counts.get(g)})`] as const,
                ),
              ]}
            />
          </div>
        </Panel>
        <Panel
          title={`客户端 · ${members.filter((c) => c.online).length} / ${members.length} 在线`}
          action={pair()}
        >
          <div className="flex flex-wrap gap-3">
            <Input
              aria-label="搜索客户端"
              className="max-w-sm"
              placeholder="搜索名称、系统、编号或备注"
              value={q}
              onChange={(e) => search(e.target.value)}
            />
          </div>
          {!filtered.length && (
            <Empty>
              {group && !members.length
                ? "此分组暂无客户端，可直接添加或从其他分组移入。"
                : data.length
                  ? "未找到匹配的客户端"
                  : "添加客户端并在对应机器上运行，之后即可绑定 Git 或本地项目。"}
            </Empty>
          )}
          {paged.rows.map((c) => (
            <Item key={c.id} variant="outline">
              <ItemMedia variant="icon">
                <Monitor />
              </ItemMedia>
              <ItemContent className="min-w-44 wrap-anywhere">
                <ItemTitle className="flex-wrap">
                  {c.name || `客户端 #${c.id}`}
                  <Badge variant={c.online ? "default" : "secondary"}>
                    {!c.enabled
                      ? "已踢下线"
                      : c.needs_pairing
                        ? "旧版 · 请重新配对"
                        : c.online
                          ? "在线"
                          : c.last_seen
                            ? "离线"
                            : "待连接"}
                  </Badge>
                  <Badge variant="outline">
                    {platforms[c.platform] || "系统待上报"}
                  </Badge>
                </ItemTitle>
                <ItemDescription className="line-clamp-none">
                  #{c.id} · {c.group_name} ·{" "}
                  {c.remote_api && c.conversation_api
                    ? "远程工具与无限轮次可用"
                    : c.directory_api
                      ? "请更新客户端以启用远程工具"
                      : "需更新客户端"}{" "}
                  · {c.catalog.filter((s) => s.type === "git").length} 个 Git
                  来源
                  {c.last_seen > 0 && ` · ${time(c.last_seen)} 最后在线`}
                  {c.current_task && ` · 正在处理 #${c.current_task}`}
                </ItemDescription>
                {c.note && (
                  <ItemDescription className="line-clamp-none">
                    {c.note}
                  </ItemDescription>
                )}
              </ItemContent>
              <ItemActions className="flex-wrap">
                <Form
                  title="分组与备注"
                  description="选择目标分组并更新备注。上线名称取自客户端配置。"
                  trigger={
                    <Button size="sm" variant="outline">
                      <Settings2 />
                      编辑
                    </Button>
                  }
                  onSave={async (d) => {
                    await api(`clients/${c.id}`, {
                      ...Object.fromEntries(d),
                      action: "edit",
                    });
                    refresh();
                  }}
                >
                  <GroupFields groups={groups} client={c} />
                </Form>
                {!!c.enabled && !c.needs_pairing && (
                  <ClientPassword
                    key={`${c.id}:${c.pair_version}`}
                    client={c}
                    refresh={refresh}
                  />
                )}
                {pair(c)}
                {!!c.enabled && (
                  <Form
                    title="踢下线"
                    description={`停止 ${c.name || "#" + c.id} 的运行中及排队任务，并撤销连接凭据。重新配对后才能上线。`}
                    trigger={
                      <Button size="sm" variant="destructive">
                        <Unplug />
                        踢下线
                      </Button>
                    }
                    submit="确认踢下线"
                    onSave={async () => {
                      await api(`clients/${c.id}`, { action: "kick" });
                      setConfig(undefined);
                      refresh();
                    }}
                  >
                    {null}
                  </Form>
                )}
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
      </div>
    </>
  );
}
