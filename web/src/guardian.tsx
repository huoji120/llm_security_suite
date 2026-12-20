import { useMemo, useState, type ReactNode } from "react";
import {
  BrainCircuit,
  CalendarClock,
  Globe,
  MessagesSquare,
  Monitor,
  PanelsTopLeft,
  ListChecks,
  Pencil,
  Play,
  Plus,
  Search,
  ClipboardCheck,
  ShieldAlert,
  Trash2,
  Wrench,
} from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { CardDescription, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { FieldDescription } from "@/components/ui/field";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { api, labels, time, type Prompt } from "./api";
import { ChatMarkdown } from "./chat-markdown";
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
  Status,
  useData,
  usePagination,
  type Refresh,
} from "./common";

export const guardianViews = [
  ["guardian-networks", "内网", Globe, "新建内网授权范围，选择在线客户端与 Agent，启动扫描并处理人工审批。"],
  ["guardian-tasks", "扫描任务", CalendarClock, "查看内网 Agent 扫描任务状态与 Token 用量。"],
  ["guardian-approvals", "人工审批", ClipboardCheck, "独立审批 Agent 的漏洞复核和深度验证请求；通过或拒绝后系统会通知主 Agent。"],
  ["guardian-risk", "风险与告警", ShieldAlert, "汇总 Agent 发现的疑似漏洞、人工登记风险和告警记录；高危/严重漏洞会自动提交人工审批。"],
  ["guardian-assets", "资产清单", PanelsTopLeft, "登记 Agent 发现的资产、服务与版本。"],
  ["guardian-memory", "记忆", BrainCircuit, "独立记忆空间，不会读取代码审计的记忆。"],
  ["guardian-forum", "论坛", MessagesSquare, "独立讨论区，不会读取代码审计的论坛。"],
  ["guardian-endpoints", "终端发现", Monitor, "只展示 Agent 扫描发现的内网终端及其操作系统、地址和暴露端口。"],
  ["guardian-tools", "工具目录", Wrench, "维护经过整理的评估工具清单与版本。"],
] as const;

type Asset = {
  id: number;
  project_id: number;
  name: string;
  endpoint: string;
  service: string;
  version: string;
  owner: string;
  notes: string;
  os: string;
  mac: string;
  ports: string;
  service_list: string;
  acknowledged: number;
  status: string;
  updated: number;
};
type Risk = {
  id: number;
  project_id: number;
  title: string;
  asset: string;
  severity: string;
  advisory: string;
  evidence: string;
  status: string;
  acknowledged: number;
  updated: number;
};
type Endpoint = {
  id: number;
  project_id: number;
  name: string;
  address: string;
  os: string;
  version: string;
  ports: string;
  mac: string;
  services: string;
  acknowledged: number;
  status: string;
  source: string;
  last_seen: number | null;
  notes: string;
  updated: number;
};
type Tool = {
  id: number;
  name: string;
  description: string;
  params: string;
  version: string;
  state: string;
  updated: number;
};
type GTask = {
  id: number;
  name: string;
  kind: string;
  scope: string;
  interval_minutes: number;
  state: string;
  last_run: number | null;
  next_run: number | null;
  notes: string;
  updated: number;
};
type Alert = {
  id: number;
  project_id: number;
  kind: string;
  asset: string;
  target: string;
  message: string;
  acknowledged: number;
  occurred: number;
};
type GMemory = {
  id: number;
  project_id: number;
  title: string;
  body: string;
  source: string;
  state: string;
  created: number;
  updated: number;
};
type Topic = {
  id: number;
  project_id: number;
  title: string;
  body: string;
  author: string;
  pinned: number;
  locked: number;
  created: number;
  updated: number;
  replies: number;
  last_activity: number;
};
type GPost = {
  id: number;
  topic_id: number;
  project_id: number;
  author: string;
  body: string;
  created: number;
};
type Network = {
  id: number;
  name: string;
  scope: string;
  model_id: number;
  agents: number;
  agent_models: number[];
  minutes: number;
  tokens: number;
  calls_limit: number;
  client_id: number;
  client_name: string;
  client_seen: number;
  client_enabled: number;
  model_name: string;
};
type ScanTask = {
  id: number;
  project_id: number;
  network: string;
  state: string;
  used: number;
  tokens: number;
  calls_used: number;
  calls_limit: number;
  created: number;
  started: number | null;
  finished: number | null;
  detail: string;
};
type Approval = {
  id: number;
  task_id: number;
  project_id: number;
  member: string;
  call_id: string;
  target: string;
  finding: string;
  plan: string;
  risk: string;
  status: string;
  decision: string;
  created: number;
  decided: number | null;
  network: string;
  task_state: string;
};
type ClientOption = {
  id: number;
  name: string;
  enabled: number;
  last_seen: number;
  remote_api: number;
  conversation_api: number;
  online: number;
};
type ModelOption = { id: number; name: string };
type GuardianData = {
  assets: Asset[];
  risks: Risk[];
  endpoints: Endpoint[];
  tools: Tool[];
  tasks: GTask[];
  alerts: Alert[];
  memory: GMemory[];
  topics: Topic[];
  posts: GPost[];
  networks: Network[];
  scan_tasks: ScanTask[];
  approvals: Approval[];
  clients: ClientOption[];
  models: ModelOption[];
};

type Mutate = (body: unknown) => Promise<void>;
type Row = Record<string, unknown> & { id: number };
type FieldSpec = {
  name: string;
  label: string;
  kind?: "text" | "textarea" | "number" | "select" | "select-number" | "bool";
  options?: readonly (readonly [string, string])[];
  required?: boolean;
  rows?: number;
  placeholder?: string;
  defaultValue?: string | number | boolean;
};
type ColumnSpec = {
  label: string;
  render: (row: Row) => ReactNode;
  className?: string;
  width?: string;
  hideBelow?: "wide" | "medium" | "small";
};

function textValue(v: unknown) {
  return v === null || v === undefined ? "" : String(v);
}

function fieldDefault(f: FieldSpec, row?: Row): string {
  if (row) {
    const v = row[f.name];
    if (f.kind === "bool") return String(Boolean(v));
    if (v !== null && v !== undefined) return String(v);
  }
  if (f.defaultValue === undefined) {
    if (f.kind === "select" || f.kind === "select-number") return f.options?.[0]?.[0] || "";
    if (f.kind === "bool") return "false";
    return "";
  }
  if (f.kind === "bool") return String(Boolean(f.defaultValue));
  return String(f.defaultValue);
}

function fieldControl(f: FieldSpec, row?: Row) {
  const def = fieldDefault(f, row);
  if (f.kind === "select" || f.kind === "select-number") {
    return (
      <Field label={f.label} key={f.name}>
        <Choice
          label={f.label}
          name={f.name}
          defaultValue={def}
          options={f.options || []}
        />
      </Field>
    );
  }
  if (f.kind === "bool") {
    return (
      <Field label={f.label} key={f.name}>
        <Choice
          label={f.label}
          name={f.name}
          defaultValue={def}
          options={[
            ["false", "否"],
            ["true", "是"],
          ]}
        />
      </Field>
    );
  }
  if (f.kind === "textarea") {
    return (
      <Field label={f.label} key={f.name}>
        <Textarea
          name={f.name}
          required={f.required}
          defaultValue={def}
          rows={f.rows || 4}
          placeholder={f.placeholder}
        />
      </Field>
    );
  }
  return (
    <Field label={f.label} key={f.name}>
      <Input
        name={f.name}
        type={f.kind === "number" ? "number" : "text"}
        min={f.kind === "number" ? 0 : undefined}
        required={f.required}
        defaultValue={def}
        placeholder={f.placeholder}
      />
    </Field>
  );
}

function collect(fields: FieldSpec[], data: FormData) {
  const out: Record<string, unknown> = {};
  for (const f of fields) {
    const raw = data.get(f.name);
    if (f.kind === "number" || f.kind === "select-number") out[f.name] = Number(raw || 0);
    else if (f.kind === "bool") out[f.name] = String(raw) === "true";
    else out[f.name] = String(raw ?? "");
  }
  return out;
}

const riskLevels = ["critical", "high", "medium", "low"] as const;
const approvalStates = ["pending", "approved", "rejected"] as const;
const recordLabels: Record<string, string> = {
  ...labels, all: "全部", approved: "已通过", rejected: "已拒绝",
  confirmed: "已确认", unconfirmed: "未确认",
};

function RecordTag({ value }: { value: string }) {
  return <Status value={value} label={recordLabels[value]} />;
}

function Preview({ value, secondary = false }: { value: string; secondary?: boolean }) {
  return (
    <span title={value} className={secondary ? "block truncate text-xs text-muted-foreground" : "block truncate"}>
      {value || "—"}
    </span>
  );
}

type RecordFilter = {
  levels: readonly string[];
  category: (row: Row) => string;
  search: string[];
  placeholder: string;
};

function CrudPanel({
  title,
  description,
  kind,
  rows,
  columns,
  fields,
  mutate,
  toolbar,
  heading,
  filter,
  actions,
  selectable = false,
  onBatchDelete,
  batchDeleteLabel,
  onBatchAcknowledge,
  pageSize = 20,
}: {
  title: string;
  description?: string;
  kind: string;
  rows: Row[];
  columns: ColumnSpec[];
  fields?: FieldSpec[];
  mutate: Mutate;
  toolbar?: ReactNode;
  heading?: ReactNode;
  filter?: RecordFilter;
  actions?: (row: Row, mutate: Mutate) => ReactNode;
  selectable?: boolean;
  onBatchDelete?: (ids: number[]) => Promise<void> | void;
  batchDeleteLabel?: string;
  onBatchAcknowledge?: (ids: number[]) => Promise<void> | void;
  pageSize?: number;
}) {
  const [category, setCategory] = useState("all");
  const [query, setQuery] = useState("");
  const [batch, setBatch] = useState(false);
  const [chosen, choose] = useState<Set<number>>(new Set());
  const keyword = query.trim().toLowerCase();
  const matches = filter && keyword
    ? rows.filter((r) => filter.search.some((key) => textValue(r[key]).toLowerCase().includes(keyword)))
    : rows;
  const visible = filter && category !== "all"
    ? matches.filter((r) => filter.category(r) === category)
    : matches;
  const paged = usePagination(visible, pageSize, `${title}:${category}:${keyword}`);
  const selecting = selectable && (!filter || batch);
  const selected = chosen.size ? visible.filter((r) => chosen.has(r.id)) : [];
  const pageRows = filter ? paged.rows : rows;
  const all = pageRows.length > 0 && pageRows.every((r) => chosen.has(r.id));
  const some = !all && pageRows.some((r) => chosen.has(r.id));
  const deletionHint = kind === "approvals"
    ? "删除后不可恢复。待审核申请将取消，已作出的审批决定不会撤销。"
    : "删除后不可恢复。";
  const toggle = (id: number, on: boolean) =>
    choose((old) => {
      const next = new Set(old);
      if (on) next.add(id);
      else next.delete(id);
      return next;
    });
  return (
    <Panel
      title={heading ?? title}
      action={
        <div className="flex flex-wrap items-center gap-2">
          {filter && selectable && (
            <Button size="sm" variant="outline" aria-pressed={batch} onClick={() => {
              setBatch(!batch);
              choose(new Set());
            }}>
              <ListChecks />{batch ? "退出批量管理" : "批量管理"}
            </Button>
          )}
          {fields && !batch && <Form
            title={`新建${title}`}
            description={description || `填写${title}信息。`}
            trigger={
              <Button size="sm">
                <Plus />
                新建
              </Button>
            }
            onSave={async (d) => {
              await mutate({ kind, action: "save", data: collect(fields, d) });
            }}
          >
            {fields.map((f) => fieldControl(f))}
          </Form>}
          {selecting && selected.length > 0 && onBatchAcknowledge && (
            <Button
              size="sm"
              variant="secondary"
              onClick={async () => {
                await onBatchAcknowledge(selected.map((r) => Number(r.id)));
              }}
            >
              <ClipboardCheck />
              确认所选 ({selected.length})
            </Button>
          )}
          {selecting && selected.length > 0 && (
            <>
              <Form
                title={`批量删除 ${selected.length} 项${title}`}
                description={deletionHint}
                submit="确认批量删除"
                trigger={
                  <Button variant="destructive" size="sm">
                    <Trash2 />
                    删除所选 ({selected.length})
                  </Button>
                }
                onSave={async () => {
                  const ids = selected.map((r) => Number(r.id));
                  if (onBatchDelete) await onBatchDelete(ids);
                  else await mutate({ kind, action: "delete", ids });
                  choose(new Set());
                  setBatch(false);
                }}
              >
                <div className="max-h-52 overflow-y-auto grid gap-1">
                  {selected.map((r) => (
                    <FieldDescription key={r.id} className="wrap-anywhere">
                      #{r.id}
                      {` · ${textValue(r.title || r.name || r.target || r.message || r.asset)}`}
                    </FieldDescription>
                  ))}
                </div>
              </Form>
              <Button size="sm" variant="ghost" onClick={() => choose(new Set())}>
                清除选择
              </Button>
            </>
          )}
        </div>
      }
    >
      {toolbar}
      {filter && (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap gap-1" role="group" aria-label={`${title}筛选`}>
            {["all", ...filter.levels].map((key) => (
              <button key={key} type="button" className="record-filter" data-tone={key}
                aria-pressed={category === key} onClick={() => {
                  setCategory(key);
                  choose(new Set());
                }}>
                {key !== "all" && <span className="record-dot" />}
                {recordLabels[key]}
                <span className="tabular-nums text-xs">{key === "all" ? matches.length : matches.filter((r) => filter.category(r) === key).length}</span>
              </button>
            ))}
          </div>
          <div className="relative w-full sm:w-64">
            <Search className="absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
            <Input type="search" aria-label={filter.placeholder} placeholder={filter.placeholder} className="h-9 pl-9" value={query}
              onChange={(e) => { setQuery(e.target.value); choose(new Set()); }} />
          </div>
        </div>
      )}
      {description && <FieldDescription>{description}</FieldDescription>}
      {batchDeleteLabel && selectable && (
        <FieldDescription className="text-xs">{batchDeleteLabel}</FieldDescription>
      )}
      <Table className={filter ? "record-table table-fixed" : undefined} data-list={kind}>
        <TableHeader>
          <TableRow>
            {selecting && (
              <TableHead className="w-10">
                <Checkbox
                  aria-label={filter ? "选择本页" : `选择全部${title}`}
                  checked={all ? true : some ? "indeterminate" : false}
                  disabled={!pageRows.length}
                  onCheckedChange={(v) => choose((old) => {
                    const next = new Set(old);
                    for (const r of pageRows) {
                      if (v === true) next.add(r.id);
                      else next.delete(r.id);
                    }
                    return next;
                  })}
                />
              </TableHead>
            )}
            {columns.map((c) => (
              <TableHead key={c.label} data-hide={c.hideBelow} style={{ width: c.width }}>{c.label}</TableHead>
            ))}
            {!batch && <TableHead className="text-right" style={{ width: filter ? (fields ? "11.5rem" : "7.5rem") : undefined }}>操作</TableHead>}
          </TableRow>
        </TableHeader>
        <TableBody>
          {!visible.length && (
            <TableRow>
              <TableCell
                colSpan={columns.length + Number(selecting) + Number(!batch)}
                className="h-24 text-center text-muted-foreground"
              >
                {keyword || category !== "all" ? "没有符合筛选条件的记录" : "暂无记录"}
              </TableCell>
            </TableRow>
          )}
          {paged.rows.map((row) => (
            <TableRow key={row.id} data-state={chosen.has(row.id) ? "selected" : undefined}>
              {selecting && (
                <TableCell onClick={(e) => e.stopPropagation()}>
                  <Checkbox
                    aria-label={`选择 #${row.id}`}
                    checked={chosen.has(Number(row.id))}
                    onCheckedChange={(v) => toggle(Number(row.id), v === true)}
                  />
                </TableCell>
              )}
              {columns.map((c) => (
                <TableCell key={c.label} data-hide={c.hideBelow} className={c.className}>
                  {c.render(row)}
                </TableCell>
              ))}
              {!batch && <TableCell>
                <div className="ml-auto flex w-max items-center gap-1">
                  {actions?.(row, mutate)}
                  {fields && <Form
                    title={`编辑${title}`}
                    description={`修改 #${row.id} 的内容。`}
                    trigger={
                      <Button size={filter ? "icon-sm" : "sm"} variant={filter ? "ghost" : "outline"} title="编辑" aria-label={`编辑 #${row.id}`}>
                        {filter ? <Pencil /> : "编辑"}
                      </Button>
                    }
                    onSave={async (d) => {
                      await mutate({
                        kind,
                        action: "save",
                        id: row.id,
                        data: collect(fields, d),
                      });
                    }}
                  >
                    {fields.map((f) => fieldControl(f, row))}
                  </Form>}
                  <Form
                    title={`删除${title} #${row.id}？`}
                    description={deletionHint}
                    submit="确认删除"
                    trigger={
                      <Button
                        size="icon-sm"
                        variant="ghost"
                        aria-label={`删除 #${row.id}`}
                        title="删除"
                        className="text-muted-foreground hover:text-destructive"
                      >
                        <Trash2 />
                      </Button>
                    }
                    onSave={async () => {
                      await mutate({ kind, action: "delete", id: row.id });
                    }}
                  >
                    {filter && <p className="wrap-anywhere">{textValue(row.title || row.target || row.message || row.asset)}</p>}
                  </Form>
                </div>
              </TableCell>}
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

function PortTags({ value }: { value: string }) {
  const ports = value
    .split(/[,，\s]+/)
    .map((p) => p.trim())
    .filter(Boolean);
  if (!ports.length) return <span className="text-muted-foreground">—</span>;
  return (
    <div className="flex flex-wrap gap-1">
      {ports.map((p, i) => (
        <Badge key={`${p}-${i}`} variant="outline" className="font-mono text-xs">
          {p}
        </Badge>
      ))}
    </div>
  );
}

function DetailRow({
  label,
  value,
}: {
  label: string;
  value: ReactNode;
}) {
  return (
    <div className="grid gap-1 border-b py-2 last:border-b-0 sm:grid-cols-[8rem_minmax(0,1fr)]">
      <dt className="text-sm font-medium text-muted-foreground">{label}</dt>
      <dd className="min-w-0 whitespace-pre-wrap wrap-anywhere text-sm">{value}</dd>
    </div>
  );
}

function AssetDetailDialog({
  asset,
  endpoint,
  open,
  onChange,
}: {
  asset: Asset;
  endpoint?: Endpoint;
  open: boolean;
  onChange: (open: boolean) => void;
}) {
  return (
    <Dialog open={open} onOpenChange={onChange}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-[min(94vw,64rem)]">
        <DialogHeader>
          <DialogTitle>{asset.name}</DialogTitle>
          <DialogDescription>{asset.endpoint || "未记录地址"}</DialogDescription>
        </DialogHeader>
        <dl className="grid gap-1">
          <DetailRow label="资产名称" value={asset.name} />
          <DetailRow label="地址 / 主机" value={asset.endpoint || "—"} />
          <DetailRow
            label="MAC 地址"
            value={<span className="font-mono">{asset.mac || "—"}</span>}
          />
          <DetailRow label="操作系统" value={asset.os || endpoint?.os || "—"} />
          <DetailRow label="系统 / 服务版本" value={asset.version || endpoint?.version || "—"} />
          <DetailRow label="负责人" value={asset.owner || "—"} />
          <DetailRow
            label="确认状态"
            value={<Status value={asset.acknowledged ? "completed" : "open"} label={asset.acknowledged ? "已知资产" : "未确认"} />}
          />
          <DetailRow label="更新时间" value={time(asset.updated)} />
          <DetailRow
            label="暴露端口"
            value={<PortTags value={asset.ports || endpoint?.ports || ""} />}
          />
          <DetailRow
            label="服务列表"
            value={
              asset.service_list || endpoint?.services ? (
                <pre className="wrap-anywhere whitespace-pre-line font-normal">
                  {asset.service_list || endpoint?.services}
                </pre>
              ) : (
                `${asset.service || "—"}${asset.version ? ` ${asset.version}` : ""}`.trim()
              )
            }
          />
          <DetailRow
            label="资产介绍 / 备注"
            value={
              asset.notes ? (
                <ChatMarkdown text={asset.notes} />
              ) : (
                "—"
              )
            }
          />
          {endpoint && (
            <>
              <DetailRow
                label="终端备注"
                value={
                  endpoint.notes ? (
                    <ChatMarkdown text={endpoint.notes} />
                  ) : (
                    "—"
                  )
                }
              />
            </>
          )}
        </dl>
      </DialogContent>
    </Dialog>
  );
}

function RiskDetailDialog({
  risk,
  asset,
  open,
  onChange,
}: {
  risk: Risk;
  asset?: Asset;
  open: boolean;
  onChange: (open: boolean) => void;
}) {
  return (
    <Dialog open={open} onOpenChange={onChange}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-[min(94vw,64rem)]">
        <DialogHeader>
          <DialogTitle>风险详情 #{risk.id}</DialogTitle>
          <DialogDescription className="wrap-anywhere">{risk.asset}</DialogDescription>
        </DialogHeader>
        <dl className="grid gap-1">
          <DetailRow
            label="漏洞标题"
            value={risk.title || risk.asset}
          />
          <DetailRow label="风险等级" value={<RecordTag value={risk.severity} />} />
          <DetailRow label="确认状态" value={risk.acknowledged ? "已确认" : "未确认"} />
          <DetailRow label="关联公告 / CVE" value={risk.advisory || "—"} />
          <DetailRow label="证据来源" value={risk.evidence || "—"} />
          <DetailRow
            label="处置状态"
            value={<Status value={risk.status} />}
          />
          <DetailRow label="更新时间" value={time(risk.updated)} />
          {asset && <DetailRow label="资产服务" value={`${asset.service || "—"} ${asset.version || ""}`.trim() || "—"} />}
          {asset && <DetailRow label="资产备注" value={asset.notes || "—"} />}
        </dl>
      </DialogContent>
    </Dialog>
  );
}

function EndpointDetailDialog({
  endpoint,
  open,
  onChange,
}: {
  endpoint: Endpoint;
  open: boolean;
  onChange: (open: boolean) => void;
}) {
  return (
    <Dialog open={open} onOpenChange={onChange}>
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-[min(94vw,64rem)]">
        <DialogHeader>
          <DialogTitle>{endpoint.name}</DialogTitle>
          <DialogDescription>{endpoint.address || "未记录地址"}</DialogDescription>
        </DialogHeader>
        <dl className="grid gap-1">
          <DetailRow label="终端名称" value={endpoint.name} />
          <DetailRow label="地址" value={endpoint.address || "—"} />
          <DetailRow
            label="MAC 地址"
            value={<span className="font-mono">{endpoint.mac || "—"}</span>}
          />
          <DetailRow label="操作系统" value={endpoint.os || "—"} />
          <DetailRow label="系统版本" value={endpoint.version || "—"} />
          <DetailRow
            label="确认状态"
            value={<RecordTag value={endpoint.acknowledged ? "confirmed" : "unconfirmed"} />}
          />
          <DetailRow
            label="暴露端口"
            value={<PortTags value={endpoint.ports} />}
          />
          <DetailRow
            label="服务列表"
            value={
              endpoint.services ? (
                <pre className="wrap-anywhere whitespace-pre-line font-normal">
                  {endpoint.services}
                </pre>
              ) : (
                "—"
              )
            }
          />
          <DetailRow label="状态" value={<Status value={endpoint.status} />} />
          <DetailRow label="最近发现" value={endpoint.last_seen ? time(endpoint.last_seen) : "—"} />
          <DetailRow label="更新时间" value={time(endpoint.updated)} />
          <DetailRow
            label="备注"
            value={
              endpoint.notes ? (
                <ChatMarkdown text={endpoint.notes} />
              ) : (
                "—"
              )
            }
          />
        </dl>
      </DialogContent>
    </Dialog>
  );
}

function AssetsPage({ data, mutate }: { data: GuardianData; mutate: Mutate }) {
  const [detail, setDetail] = useState<Asset | null>(null);
  const endpointFor = (r: Asset) =>
    data.endpoints.find(
      (e) =>
        (r.mac && e.mac && r.mac.toLowerCase() === e.mac.toLowerCase()) ||
        (e.address && e.address === r.endpoint),
    );
  return (
    <>
      <CrudPanel
        title="资产清单"
        description="点击资产查看详情；勾选可批量确认或删除当前内网的资产记录。"
        kind="assets"
        mutate={mutate}
        rows={data.assets as unknown as Row[]}
        selectable
        onBatchAcknowledge={async (ids) => {
          await mutate({ kind: "assets", action: "ack", ids, data: { acknowledged: true } });
        }}
        fields={[
          { name: "name", label: "资产名称", required: true },
          { name: "endpoint", label: "地址 / 主机名" },
          { name: "mac", label: "MAC 地址", placeholder: "AA:BB:CC:DD:EE:FF" },
          { name: "os", label: "操作系统", placeholder: "Linux / Windows / OpenWrt" },
          { name: "service", label: "主服务" },
          { name: "version", label: "版本" },
          { name: "ports", label: "暴露端口", placeholder: "22/tcp,80/tcp,443/tcp" },
          { name: "service_list", label: "服务列表", kind: "textarea", placeholder: "22/tcp ssh\n80/tcp http" },
          { name: "owner", label: "负责人" },
          { name: "notes", label: "介绍 / 备注", kind: "textarea" },
        ]}
        columns={[
          {
            label: "资产",
            className: "max-w-sm whitespace-normal wrap-anywhere",
            render: (r) => (
              <Button
                variant="link"
                className="h-auto max-w-full px-0 text-left font-medium line-clamp-2 whitespace-normal wrap-anywhere"
                onClick={() => setDetail(r as unknown as Asset)}
              >
                {textValue(r.name)}
              </Button>
            ),
          },
          {
            label: "所属终端",
            className: "max-w-36 whitespace-normal wrap-anywhere",
            render: (r) => (
              <span title={textValue(r.endpoint)}>{textValue(r.endpoint) || "—"}</span>
            ),
          },
          {
            label: "操作系统 / MAC",
            className: "max-w-48 whitespace-normal wrap-anywhere",
            render: (r) => (
              <>
                <Preview value={textValue(r.os)} />
                {!!r.mac && (
                  <CardDescription className="font-mono">{textValue(r.mac)}</CardDescription>
                )}
              </>
            ),
          },
          {
            label: "暴露端口",
            className: "max-w-44",
            render: (r) => <PortTags value={textValue(r.ports)} />,
          },
          {
            label: "服务列表",
            className: "max-w-sm whitespace-normal wrap-anywhere",
            render: (r) => (
              <span className="line-clamp-2" title={textValue(r.service_list) || textValue(r.service)}>
                {textValue(r.service_list) || textValue(r.service) || "—"}
                {r.version ? ` · ${textValue(r.version)}` : ""}
              </span>
            ),
          },
          { label: "确认", render: (r) => <Status value={Number(r.acknowledged) ? "completed" : "open"} label={r.acknowledged ? "已知资产" : "未确认"} /> },
          { label: "负责人", render: (r) => textValue(r.owner) || "—" },
          {
            label: "更新时间",
            render: (r) => time(Number(r.updated) || 0),
          },
        ]}
        actions={(row, run) => (
          <Action
            run={() =>
              run({
                kind: "assets",
                action: "ack",
                id: row.id,
                data: { acknowledged: !Number(row.acknowledged) },
              })
            }
          >
            {Number(row.acknowledged) ? "取消确认" : "确认"}
          </Action>
        )}
      />
      {detail && (
        <AssetDetailDialog
          asset={detail}
          endpoint={endpointFor(detail)}
          open
          onChange={(open) => {
            if (!open) setDetail(null);
          }}
        />
      )}
    </>
  );
}

function RisksPage({ data, mutate }: { data: GuardianData; mutate: Mutate }) {
  const [detail, setDetail] = useState<Risk | null>(null);
  const [alerts, showAlerts] = useState(false);
  const heading = (
    <div className="flex gap-5" role="group" aria-label="记录类型">
      <button className="record-tab" aria-pressed={!alerts} onClick={() => showAlerts(false)}>
        <ShieldAlert />风险清单 <span>{data.risks.length}</span>
      </button>
      <button className="record-tab" aria-pressed={alerts} onClick={() => showAlerts(true)}>
        <CalendarClock />其他告警 <span>{data.alerts.length}</span>
      </button>
    </div>
  );
  if (alerts) return <AlertsPanel data={data} mutate={mutate} heading={heading} />;
  const assetFor = (r: Risk) =>
    data.assets.find((a) => a.endpoint && (a.endpoint === r.asset || r.asset.startsWith(a.endpoint)));
  return (
    <>
      <CrudPanel
        title="风险"
        heading={heading}
        filter={{
          levels: riskLevels,
          category: (r) => textValue(r.severity),
          search: ["title", "asset", "advisory", "evidence"],
          placeholder: "搜索风险、资产、CVE 或证据",
        }}
        kind="risks"
        mutate={mutate}
        rows={data.risks as unknown as Row[]}
        selectable
        fields={[
          { name: "title", label: "漏洞标题", placeholder: "疑似漏洞摘要" },
          { name: "asset", label: "资产", required: true },
          {
            name: "severity",
            label: "风险等级",
            kind: "select",
            options: [
              ["critical", "严重"],
              ["high", "高危"],
              ["medium", "中危"],
              ["low", "低危"],
            ],
            defaultValue: "high",
          },
          { name: "advisory", label: "关联公告 / CVE" },
          { name: "evidence", label: "证据来源", kind: "textarea" },
          {
            name: "status",
            label: "处置状态",
            kind: "select",
            options: [
              ["open", "待处理"],
              ["fixed", "已修复"],
              ["dismissed", "误报"],
              ["accepted", "接受风险"],
            ],
            defaultValue: "open",
          },
        ]}
        columns={[
          {
            label: "等级",
            width: "5.5rem",
            render: (r) => <RecordTag value={textValue(r.severity)} />,
          },
          {
            label: "风险 / 资产",
            width: "var(--risk-title-width, 32%)",
            render: (r) => (
              <button className="record-link" onClick={() => setDetail(r as unknown as Risk)}>
                <Preview value={textValue(r.title || r.asset)} />
                {!!r.title && <Preview value={textValue(r.asset)} secondary />}
              </button>
            ),
          },
          {
            label: "关联公告 / CVE",
            width: "15%",
            hideBelow: "wide",
            render: (r) => <Preview value={textValue(r.advisory)} />,
          },
          {
            label: "证据摘要",
            hideBelow: "medium",
            render: (r) => (
              <button className="record-excerpt" title={textValue(r.evidence)} onClick={() => setDetail(r as unknown as Risk)}>
                {textValue(r.evidence) || "—"}
              </button>
            ),
          },
          {
            label: "处置 / 确认",
            hideBelow: "small",
            width: "6.5rem",
            render: (r) => (
              <div className="grid justify-items-start gap-1">
                <RecordTag value={textValue(r.status)} />
                <Preview value={r.acknowledged ? "已确认" : "未确认"} secondary />
              </div>
            ),
          },
        ]}
        actions={(row, run) => (
          <Action
            run={() =>
              run({
                kind: "risks",
                action: "ack",
                id: row.id,
                data: { acknowledged: !Number(row.acknowledged) },
              })
            }
          >
            {Number(row.acknowledged) ? "取消确认" : "确认"}
          </Action>
        )}
      />
      {detail && (
        <RiskDetailDialog
          risk={detail}
          asset={assetFor(detail)}
          open
          onChange={(open) => {
            if (!open) setDetail(null);
          }}
        />
      )}
    </>
  );
}

function EndpointsPage({ data, mutate }: { data: GuardianData; mutate: Mutate }) {
  const paged = usePagination(data.endpoints, 20, "endpoints");
  const [chosen, choose] = useState<Set<number>>(new Set()),
    [detail, setDetail] = useState<Endpoint | null>(null);
  const all = data.endpoints.length > 0 && data.endpoints.every((r) => chosen.has(r.id));
  const some = data.endpoints.some((r) => chosen.has(r.id));
  const toggle = (id: number, on: boolean) =>
    choose((old) => {
      const next = new Set(old);
      if (on) next.add(id);
      else next.delete(id);
      return next;
    });
  const selected = data.endpoints.filter((r) => chosen.has(r.id));
  return (
    <>
      <Panel
        title={`终端发现 · ${data.endpoints.length}`}
        action={
          selected.length > 0 ? (
            <div className="flex flex-wrap items-center gap-2">
              <Button
                size="sm"
                variant="secondary"
                onClick={async () => {
                  await mutate({
                    kind: "endpoints",
                    action: "ack",
                    ids: selected.map((r) => r.id),
                    data: { acknowledged: true },
                  });
                }}
              >
                <ClipboardCheck />
                确认所选 ({selected.length})
              </Button>
              <Form
              title={`批量删除 ${selected.length} 个终端发现`}
              description="永久删除所选终端记录；Agent 下次扫描发现同一终端会重新登记。"
              submit="确认批量删除"
              trigger={
                <Button variant="destructive" size="sm">
                  <Trash2 />
                  删除所选 ({selected.length})
                </Button>
              }
              onSave={async () => {
                await mutate({
                  kind: "endpoints",
                  action: "delete",
                  ids: selected.map((r) => r.id),
                });
                choose(new Set());
              }}
            >
              <div className="max-h-52 overflow-y-auto grid gap-1">
                {selected.map((r) => (
                  <FieldDescription key={r.id} className="wrap-anywhere">
                    #{r.id} · {r.name || r.address}
                  </FieldDescription>
                ))}
              </div>
            </Form>
            </div>
          ) : (
            <FieldDescription className="text-xs">
              勾选终端后可批量删除
            </FieldDescription>
          )
        }
      >
        <FieldDescription>
          只保存 Agent 在内网扫描中发现并登记的终端。点击终端查看完整操作系统、MAC、端口和服务列表；勾选可批量确认或删除当前内网记录。
        </FieldDescription>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead className="w-10">
                <Checkbox
                  aria-label="选择全部终端发现"
                  checked={all ? true : some ? "indeterminate" : false}
                  disabled={!data.endpoints.length}
                  onCheckedChange={(v) =>
                    choose(() =>
                      v === true
                        ? new Set(data.endpoints.map((e) => e.id))
                        : new Set(),
                    )
                  }
                />
              </TableHead>
              <TableHead>终端名称</TableHead>
              <TableHead>地址 / MAC</TableHead>
              <TableHead>操作系统</TableHead>
              <TableHead>暴露端口</TableHead>
              <TableHead>服务列表</TableHead>
              <TableHead>确认</TableHead>
              <TableHead>状态</TableHead>
              <TableHead>最近发现</TableHead>
              <TableHead>备注</TableHead>
              <TableHead className="text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {!data.endpoints.length && (
              <TableRow>
                <TableCell
                  colSpan={10}
                  className="h-24 text-center text-muted-foreground"
                >
                  暂无 Agent 发现的终端
                </TableCell>
              </TableRow>
            )}
            {paged.rows.map((e) => (
              <TableRow
                key={e.id}
                className="cursor-pointer"
                data-state={chosen.has(e.id) ? "selected" : undefined}
                onClick={() => setDetail(e)}
              >
                <TableCell onClick={(ev) => ev.stopPropagation()}>
                  <Checkbox
                    aria-label={`选择 ${e.name || e.address}`}
                    checked={chosen.has(e.id)}
                    onCheckedChange={(v) => toggle(e.id, v === true)}
                  />
                </TableCell>
                <TableCell className="font-medium max-w-48 whitespace-normal wrap-anywhere">
                  <Button variant="link" className="h-auto max-w-full px-0 text-left font-medium whitespace-normal wrap-anywhere">
                    <span className="line-clamp-2" title={e.name}>{e.name || e.address || "未命名"}</span>
                  </Button>
                </TableCell>
                <TableCell className="max-w-44 whitespace-normal wrap-anywhere">
                  {e.address || "—"}
                  {!!e.mac && (
                    <CardDescription className="font-mono">{e.mac}</CardDescription>
                  )}
                </TableCell>
                <TableCell>
                  {e.os || "—"}
                  {e.version && (
                    <CardDescription>{e.version}</CardDescription>
                  )}
                </TableCell>
                <TableCell className="max-w-44">
                  <PortTags value={e.ports} />
                </TableCell>
                <TableCell className="max-w-sm whitespace-normal wrap-anywhere">
                  <span className="line-clamp-2" title={e.services}>{e.services || "—"}</span>
                </TableCell>
                <TableCell>
                  <RecordTag value={e.acknowledged ? "confirmed" : "unconfirmed"} />
                </TableCell>
                <TableCell>
                  <Status value={e.status} />
                </TableCell>
                <TableCell>{e.last_seen ? time(e.last_seen) : "—"}</TableCell>
                <TableCell className="max-w-64 whitespace-normal wrap-anywhere">
                  <span className="line-clamp-2" title={e.notes}>{e.notes || "—"}</span>
                </TableCell>
                <TableCell onClick={(ev) => ev.stopPropagation()}>
                  <Form
                    title={`编辑终端 #${e.id}`}
                    description="修正 Agent 登记的终端信息；MAC 地址在同一内网只能绑定一个记录。"
                    trigger={
                      <Button size="sm" variant="outline">
                        编辑
                      </Button>
                    }
                    onSave={async (d) => {
                      const fields = {
                        name: String(d.get("name") ?? ""),
                        address: String(d.get("address") ?? ""),
                        os: String(d.get("os") ?? ""),
                        version: String(d.get("version") ?? ""),
                        mac: String(d.get("mac") ?? ""),
                        ports: String(d.get("ports") ?? ""),
                        services: String(d.get("services") ?? ""),
                        notes: String(d.get("notes") ?? ""),
                        acknowledged: String(d.get("acknowledged")) === "true",
                      };
                      await mutate({
                        kind: "endpoints",
                        action: "save",
                        id: e.id,
                        data: fields,
                      });
                    }}
                  >
                    <Field label="终端名称">
                      <Input name="name" defaultValue={e.name} required />
                    </Field>
                    <Field label="地址">
                      <Input name="address" defaultValue={e.address} />
                    </Field>
                    <Field label="MAC 地址">
                      <Input name="mac" defaultValue={e.mac} placeholder="AA:BB:CC:DD:EE:FF" />
                    </Field>
                    <Field label="操作系统">
                      <Input name="os" defaultValue={e.os} />
                    </Field>
                    <Field label="系统版本">
                      <Input name="version" defaultValue={e.version} />
                    </Field>
                    <Field label="暴露端口">
                      <Textarea name="ports" defaultValue={e.ports} placeholder="22/tcp,80/tcp,443/tcp" />
                    </Field>
                    <Field label="服务列表">
                      <Textarea name="services" defaultValue={e.services} placeholder="22/tcp ssh" />
                    </Field>
                    <Field label="备注">
                      <Textarea name="notes" defaultValue={e.notes} />
                    </Field>
                    <Field label="已确认">
                      <Choice
                        label="已确认"
                        name="acknowledged"
                        defaultValue={e.acknowledged ? "true" : "false"}
                        options={[
                          ["true", "是"],
                          ["false", "否"],
                        ]}
                      />
                    </Field>
                  </Form>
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
      {detail && (
        <EndpointDetailDialog
          endpoint={detail}
          open
          onChange={(open) => {
            if (!open) setDetail(null);
          }}
        />
      )}
    </>
  );
}

function ToolsPage({ data, mutate }: { data: GuardianData; mutate: Mutate }) {
  return (
    <CrudPanel
      title="工具目录"
      description="维护经过整理的评估工具清单与版本；勾选可批量删除记录。"
      kind="tools"
      mutate={mutate}
      rows={data.tools as unknown as Row[]}
      selectable
      fields={[
        { name: "name", label: "名称", required: true },
        { name: "description", label: "说明", kind: "textarea" },
        { name: "params", label: "参数说明", kind: "textarea" },
        { name: "version", label: "版本", defaultValue: "1" },
        {
          name: "state",
          label: "状态",
          kind: "select",
          options: [
            ["active", "已启用"],
            ["disabled", "已停用"],
          ],
          defaultValue: "active",
        },
      ]}
      columns={[
        { label: "名称", render: (r) => textValue(r.name) },
        {
          label: "说明",
          className: "max-w-md whitespace-normal wrap-anywhere",
          render: (r) => textValue(r.description) || "—",
        },
        {
          label: "参数说明",
          className: "max-w-md whitespace-normal wrap-anywhere",
          render: (r) => textValue(r.params) || "—",
        },
        { label: "版本", render: (r) => textValue(r.version) || "—" },
        { label: "状态", render: (r) => <Status value={textValue(r.state)} /> },
      ]}
    />
  );
}

function NetworksPage({ data, mutate }: { data: GuardianData; mutate: Mutate }) {
  const clients = data.clients.filter((c) => c.online && c.remote_api);
  const { data: promptVersions } = useData<Prompt[]>("prompts", 0, 5000);
  const defaultPrompt =
    promptVersions?.find((p) => p.scope === "guardian")?.body || "";
  const fields: FieldSpec[] = [
    { name: "name", label: "内网名称", required: true, placeholder: "例如：办公网" },
    {
      name: "scope",
      label: "授权范围（CIDR / IP / 域名）",
      kind: "textarea",
      required: true,
      rows: 4,
      placeholder: "例如 10.0.0.0/24、192.168.1.10 或 https://app.example.com",
    },
    {
      name: "client_id",
      label: "在线执行客户端",
      kind: "select-number",
      required: true,
      options: clients.map((c) => [String(c.id), `${c.name} · 在线`]),
    },
    {
      name: "model_id",
      label: "主模型",
      kind: "select-number",
      required: true,
      options: data.models.map((m) => [String(m.id), m.name]),
    },
    { name: "agents", label: "Agent 上限（含主 Agent）", kind: "number", defaultValue: 2 },
    { name: "minutes", label: "时间上限（分钟，0 不限）", kind: "number", defaultValue: 30 },
    { name: "tokens", label: "Token 上限（0 不限）", kind: "number", defaultValue: 100000 },
    { name: "calls", label: "工具调用次数上限（0 不限）", kind: "number", defaultValue: 10000 },
  ];
  return (
    <div className="grid gap-4">
      <CrudPanel
        title="内网"
        description="新建内网并选择在线客户端、主模型和 Agent 人数，点击“开始扫描”启动 Agent 评估。Agent 只能在授权范围内发现资产、服务和疑似漏洞，严禁利用漏洞；需要进入系统或深度验证时必须提交人工审批，批准后系统向主 Agent 发送“人审核通过，可以执行”。"
        kind="networks"
        mutate={mutate}
        rows={data.networks as unknown as Row[]}
        fields={fields}
        columns={[
          {
            label: "内网 / 授权范围",
            className: "max-w-md whitespace-normal wrap-anywhere",
            render: (r) => (
              <>
                <div className="font-medium">{textValue(r.name)}</div>
                <CardDescription className="whitespace-pre-wrap">{textValue(r.scope)}</CardDescription>
              </>
            ),
          },
          {
            label: "执行客户端",
            render: (r) => textValue(r.client_name) || "—",
          },
          {
            label: "模型 / Agent",
            render: (r) => (
              <>
                {textValue(r.model_name) || "未配置"}
                <CardDescription>最多 {textValue(r.agents)} 个 Agent</CardDescription>
              </>
            ),
          },
          {
            label: "预算",
            render: (r) => (
              <>
                {textValue(r.minutes)} 分钟 · {textValue(r.calls_limit)} 次
                <CardDescription>{textValue(r.tokens)} Token</CardDescription>
              </>
            ),
          },
        ]}
        actions={(row) => {
          const active = data.scan_tasks.find(
            (t) => t.project_id === row.id && (t.state === "running" || t.state === "queued"),
          );
          return (
          <Form
            key={`scan-${row.id}-${defaultPrompt}`}
            title="确认提示词并启动内网扫描"
            description={
              active
                ? `${textValue(row.name)} · 已有 ${active.state === "queued" ? "排队中" : "运行中"}任务 #${active.id}`
                : `${textValue(row.name)} · 授权范围：${textValue(row.scope)}`
            }
            submit="确认提示词并启动"
            trigger={
              <Button
                size="sm"
                variant="outline"
                disabled={!!active}
                title={active ? `扫描任务 #${active.id} 正在运行` : undefined}
              >
                <Play />
                {active ? "扫描中" : "开始扫描"}
              </Button>
            }
            onSave={async (d) => {
              if (active)
                throw Error(`该内网已有扫描任务 #${active.id} 正在运行`);
              if (!d.has("confirm_prompt"))
                throw Error("请先确认提示词后再启动扫描");
              const prompt = String(d.get("prompt") || "").trim();
              if (!prompt) throw Error("任务提示词不能为空");
              await mutate({
                kind: "networks",
                action: "scan",
                id: row.id,
                data: { prompt },
              });
            }}
          >
            <Field label="内网扫描提示词（默认使用系统设置的内网扫描提示词，可自定义）">
              <Textarea
                name="prompt"
                required
                rows={12}
                defaultValue={defaultPrompt}
              />
            </Field>
            <label className="flex items-center gap-2 text-sm">
              <Checkbox
                name="confirm_prompt"
                id={`guardian-confirm-${row.id}`}
              />
              我已确认提示词，启动扫描
            </label>
          </Form>
          );
        }}
      />
    </div>
  );
}

function ApprovalsPage({ data, mutate }: { data: GuardianData; mutate: Mutate }) {
  const [selected, select] = useState<number>();
  const detail = data.approvals.find((r) => r.id === selected);
  const riskLabel = (risk: string) => riskLevels.find((level) => level === risk) ? labels[risk] : risk;
  return (
    <>
      <CrudPanel
        title="审批"
        heading={<span className="flex items-center gap-2"><ClipboardCheck className="size-5 text-primary" />审批记录</span>}
        kind="approvals"
        rows={data.approvals as unknown as Row[]}
        mutate={mutate}
        selectable
        filter={{
          levels: approvalStates,
          category: (r) => textValue(r.status),
          search: ["id", "task_id", "target", "finding", "plan", "risk", "decision"],
          placeholder: "搜索目标、任务或审批内容",
        }}
        columns={[
          {
            label: "审批状态",
            width: "6.5rem",
            render: (r) => <RecordTag value={textValue(r.status)} />,
          },
          {
            label: "目标 / 来源",
            width: "21%",
            render: (r) => (
              <button className="record-link" onClick={() => select(r.id)}>
                <Preview value={textValue(r.target)} />
                <Preview value={`任务 #${r.task_id} · ${textValue(r.member)}`} secondary />
              </button>
            ),
          },
          ...([ ["申请内容", "finding"], ["拟执行动作", "plan"] ] as const).map(([label, key]) => ({
            label,
            hideBelow: key === "plan" ? "small" as const : undefined,
            render: (r: Row) => (
              <button className="record-excerpt" title={textValue(r[key])} onClick={() => select(r.id)}>
                {textValue(r[key]) || "—"}
              </button>
            ),
          })),
          {
            label: "风险",
            width: "6rem",
            hideBelow: "medium",
            render: (r) => riskLevels.some((level) => level === r.risk)
              ? <RecordTag value={textValue(r.risk)} />
              : <Preview value={textValue(r.risk)} />,
          },
          {
            label: "申请时间",
            width: "8rem",
            hideBelow: "wide",
            render: (r) => <span className="text-xs tabular-nums text-muted-foreground">{time(Number(r.created))}</span>,
          },
        ]}
        actions={(r) => (
          <Button size="sm" variant={r.status === "pending" ? "outline" : "ghost"} onClick={() => select(r.id)}>
            {r.status === "pending" ? "审核" : "详情"}
          </Button>
        )}
      />
      {detail && (
        <Dialog open onOpenChange={(open) => !open && select(undefined)}>
          <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-[min(94vw,50rem)]">
            <DialogHeader>
              <DialogTitle className="flex items-center gap-3">
                人工审批 #{detail.id} <RecordTag value={detail.status} />
              </DialogTitle>
              <DialogDescription className="wrap-anywhere">
                {detail.network} · 任务 #{detail.task_id}（{labels[detail.task_state] || detail.task_state}） · {detail.member}
              </DialogDescription>
            </DialogHeader>
            <dl className="grid min-w-0 grid-cols-1 gap-1">
              <DetailRow label="目标" value={detail.target} />
              <DetailRow label="申请内容" value={detail.finding} />
              <DetailRow label="拟执行动作" value={detail.plan} />
              <DetailRow label="风险" value={riskLabel(detail.risk) || "—"} />
              <DetailRow label="申请时间" value={time(detail.created)} />
              {detail.decided && <DetailRow label="审批时间" value={time(detail.decided)} />}
              {detail.decision && <DetailRow label="审批意见" value={detail.decision} />}
            </dl>
            {detail.status === "pending" && (
              <div className="flex flex-wrap items-center justify-end gap-2 border-t pt-4">
                <FieldDescription className="mr-auto">审批结果会发送给主 Agent。</FieldDescription>
                <Form
                  title={`拒绝人工审批 #${detail.id}`}
                  description="拒绝原因会发送给主 Agent。"
                  submit="确认拒绝"
                  trigger={<Button size="sm" variant="outline">拒绝</Button>}
                  onSave={async (d) => {
                    await mutate({ kind: "approvals", action: "reject", id: detail.id, data: { reason: String(d.get("reason") || "") } });
                    select(undefined);
                  }}
                >
                  <Field label="拒绝原因">
                    <Textarea name="reason" required rows={3} maxLength={1000} />
                  </Field>
                </Form>
                <Action run={async () => {
                  await mutate({ kind: "approvals", action: "approve", id: detail.id, data: { reason: "" } });
                  select(undefined);
                }}>通过</Action>
              </div>
            )}
          </DialogContent>
        </Dialog>
      )}
    </>
  );
}

function TasksPage({
  data,
  select,
  refresh,
}: {
  data: GuardianData;
  select: (id: number) => void;
  refresh: Refresh;
}) {
  const paged = usePagination(data.scan_tasks, 20, "scan-tasks");
  const [chosen, choose] = useState<Set<number>>(new Set());
  const selectable = data.scan_tasks.filter(
    (t) => t.state !== "running" && t.state !== "queued",
  );
  const selected = selectable.filter((t) => chosen.has(t.id));
  const all =
    selectable.length > 0 &&
    selectable.every((t) => chosen.has(t.id));
  const some = selectable.some((t) => chosen.has(t.id)) && !all;
  const toggle = (id: number, on: boolean) =>
    choose((old) => {
      const next = new Set(old);
      if (on) next.add(id);
      else next.delete(id);
      return next;
    });
  return (
    <Panel
      title={`扫描任务 · ${data.scan_tasks.length}`}
      action={
        selected.length > 0 ? (
          <>
            <Form
              title={`批量删除 ${selected.length} 个扫描任务`}
              description="永久删除所选任务记录及其断点、会话历史和工具调用；内网资产、风险、告警和审批记录不会因此删除。运行中或排队中的任务不可选。"
              submit="确认批量删除"
              trigger={
                <Button variant="destructive" size="sm">
                  <Trash2 />
                  删除所选 ({selected.length})
                </Button>
              }
              onSave={async () => {
                await api("tasks/delete", {
                  confirm: true,
                  ids: selected.map((t) => t.id),
                });
                choose(new Set());
                refresh();
              }}
            >
              <div className="max-h-52 overflow-y-auto grid gap-1">
                {selected.map((t) => (
                  <FieldDescription key={t.id} className="wrap-anywhere">
                    #{t.id} · {t.network} · {t.state}
                  </FieldDescription>
                ))}
              </div>
            </Form>
            <Button size="sm" variant="ghost" onClick={() => choose(new Set())}>
              清除选择
            </Button>
          </>
        ) : (
          <FieldDescription className="text-xs">
            勾选已结束任务后可批量删除
          </FieldDescription>
        )
      }
    >
      <FieldDescription>
        内网扫描在“内网”页选择在线客户端、Agent 和模型后启动；Agent 只发现资产、服务与疑似漏洞，需要深度验证时必须先通过人工审批。批准后主 Agent 会收到“人审核通过，可以执行”的消息并沿用原上下文继续。
        点击任务可进入 Agent 对话和上下文，查看模型思考、工具调用与 Token 用量；运行中的任务可在此停止，已结束任务可批量删除。
      </FieldDescription>
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead className="w-10">
              <Checkbox
                aria-label="选择全部可删除扫描任务"
                checked={all ? true : some ? "indeterminate" : false}
                disabled={!selectable.length}
                onCheckedChange={(v) =>
                  choose(() =>
                    v === true
                      ? new Set(selectable.map((t) => t.id))
                      : new Set(),
                  )
                }
              />
            </TableHead>
            <TableHead>任务 / 内网</TableHead>
            <TableHead>状态</TableHead>
            <TableHead>Token 用量</TableHead>
            <TableHead>调用次数</TableHead>
            <TableHead>创建时间</TableHead>
            <TableHead>开始 / 结束</TableHead>
            <TableHead>详情</TableHead>
            <TableHead className="text-right">操作</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {!data.scan_tasks.length && (
            <TableRow>
              <TableCell colSpan={9} className="h-24 text-center text-muted-foreground">
                暂无内网扫描任务
              </TableCell>
            </TableRow>
          )}
          {paged.rows.map((t) => (
            <TableRow
              key={t.id}
              className="cursor-pointer"
              data-state={chosen.has(t.id) ? "selected" : undefined}
              onClick={() => select(t.id)}
            >
              <TableCell onClick={(e) => e.stopPropagation()}>
                <Checkbox
                  aria-label={`选择扫描任务 #${t.id}`}
                  checked={chosen.has(t.id)}
                  disabled={t.state === "running" || t.state === "queued"}
                  onCheckedChange={(v) => toggle(t.id, v === true)}
                />
              </TableCell>
              <TableCell>
                <Button variant="link" className="h-auto px-0 font-medium">
                  #{t.id} · {t.network}
                </Button>
              </TableCell>
              <TableCell><Status value={t.state} /></TableCell>
              <TableCell>{t.used} / {t.tokens || "不限"}</TableCell>
              <TableCell>
                {t.calls_used} / {t.calls_limit || "不限"}
              </TableCell>
              <TableCell>{time(t.created)}</TableCell>
              <TableCell>
                {t.started ? time(t.started) : "—"} / {t.finished ? time(t.finished) : "—"}
              </TableCell>
              <TableCell className="max-w-md whitespace-normal wrap-anywhere">
                {t.detail || "—"}
              </TableCell>
              <TableCell onClick={(e) => e.stopPropagation()}>
                {t.state === "running" || t.state === "queued" ? (
                  <div className="flex justify-end">
                    <Action
                      danger
                      run={async () => {
                        await api(`tasks/${t.id}/cancel`, {});
                        refresh();
                      }}
                    >
                      停止任务
                    </Action>
                  </div>
                ) : (
                  <CardDescription className="text-right">—</CardDescription>
                )}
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
function AlertsPanel({ data, mutate, heading }: { data: GuardianData; mutate: Mutate; heading: ReactNode }) {
  const [detail, setDetail] = useState<Alert | null>(null);
  return (
    <>
    <CrudPanel
      title="告警"
      heading={heading}
      filter={{
        levels: ["unconfirmed", "confirmed"],
        category: (r) => r.acknowledged ? "confirmed" : "unconfirmed",
        search: ["asset", "target", "message"],
        placeholder: "搜索资产、通知对象或内容",
      }}
      kind="alerts"
      mutate={mutate}
      rows={data.alerts as unknown as Row[]}
      selectable
      fields={[
        {
          name: "kind",
          label: "事件类型",
          kind: "select",
          options: [
            ["service", "新增服务"],
            ["other", "其他"],
          ],
          defaultValue: "service",
        },
        { name: "asset", label: "相关资产" },
        { name: "target", label: "通知对象" },
        { name: "message", label: "事件内容", kind: "textarea", required: true },
        {
          name: "acknowledged",
          label: "确认状态",
          kind: "bool",
          defaultValue: false,
        },
      ]}
      columns={[
        {
          label: "发生时间",
          width: "8.5rem",
          hideBelow: "medium",
          render: (r) => time(Number(r.occurred) || 0),
        },
        {
          label: "事件类型",
          width: "6rem",
          render: (r) => labels[textValue(r.kind)] || textValue(r.kind),
        },
        {
          label: "相关资产",
          width: "18%",
          hideBelow: "small",
          render: (r) => <Preview value={textValue(r.asset)} />,
        },
        {
          label: "通知对象",
          width: "15%",
          hideBelow: "wide",
          render: (r) => <Preview value={textValue(r.target)} />,
        },
        {
          label: "告警内容",
          render: (r) => (
            <button className="record-excerpt" title={textValue(r.message)} onClick={() => setDetail(r as unknown as Alert)}>
              {textValue(r.message)}
            </button>
          ),
        },
        {
          label: "确认状态",
          width: "6rem",
          render: (r) => <RecordTag value={r.acknowledged ? "confirmed" : "unconfirmed"} />,
        },
      ]}
      actions={(row, run) => (
        <Action
          run={() =>
            run({
              kind: "alerts",
              action: "ack",
              id: row.id,
              data: { acknowledged: !row.acknowledged },
            })
          }
        >
          {row.acknowledged ? "取消确认" : "确认"}
        </Action>
      )}
    />
    {detail && (
      <Dialog open onOpenChange={(o) => !o && setDetail(null)}>
        <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-[min(94vw,64rem)]">
          <DialogHeader>
            <DialogTitle>告警详情</DialogTitle>
            <DialogDescription className="wrap-anywhere">{detail.asset || "未记录资产"}</DialogDescription>
          </DialogHeader>
          <dl className="grid gap-1">
            <DetailRow
              label="事件类型"
              value={labels[detail.kind] || detail.kind}
            />
            <DetailRow label="发生时间" value={time(detail.occurred)} />
            <DetailRow label="相关资产" value={detail.asset || "—"} />
            <DetailRow label="通知对象" value={detail.target || "—"} />
            <DetailRow label="事件内容" value={detail.message || "—"} />
            <DetailRow
              label="确认状态"
              value={detail.acknowledged ? "已确认" : "未确认"}
            />
          </dl>
        </DialogContent>
      </Dialog>
    )}
    </>
  );
}

function MemoryPage({ data, mutate }: { data: GuardianData; mutate: Mutate }) {
  const [q, setQ] = useState(""),
    [detail, setDetail] = useState<GMemory | null>(null);
  const rows = data.memory.filter((m) =>
    [m.title, m.body, m.source].join(" ").toLowerCase().includes(q.toLowerCase()),
  );
  return (
    <>
    <CrudPanel
      title="记忆"
      description="内网安全评估的独立记忆，同一内网的主/子 Agent 可通过 guardian_memory 工具搜索、保存和更新，并在新任务开始时自动召回。不会读取或写入代码审计记忆。点击主题查看完整正文；勾选可批量删除当前内网记录。"
      kind="memory"
      mutate={mutate}
      rows={rows as unknown as Row[]}
      selectable
      toolbar={
        <div className="flex items-center gap-2">
          <Search className="size-4 text-muted-foreground" />
          <Input
            type="search"
            aria-label="搜索内网评估记忆"
            placeholder="搜索主题、来源或正文"
            value={q}
            onChange={(e) => setQ(e.target.value)}
          />
        </div>
      }
      fields={[
        { name: "title", label: "主题", required: true },
        { name: "body", label: "正文", kind: "textarea", required: true, rows: 6 },
        { name: "source", label: "来源", defaultValue: "手动" },
      ]}
      columns={[
        {
          label: "主题",
          render: (r) => (
            <Button
              variant="link"
              className="h-auto px-0 text-left font-medium"
              onClick={() => setDetail(r as unknown as GMemory)}
            >
              {textValue(r.title)}
            </Button>
          ),
        },
        { label: "来源", render: (r) => textValue(r.source) || "—" },
        {
          label: "生效状态",
          render: (r) => <Status value={textValue(r.state)} />,
        },
        {
          label: "整理时间",
          render: (r) => time(Number(r.updated) || 0),
        },
      ]}
    />
    {detail && (
      <Dialog open onOpenChange={(o) => !o && setDetail(null)}>
        <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-[min(94vw,64rem)]">
          <DialogHeader>
            <DialogTitle>{detail.title}</DialogTitle>
            <DialogDescription>{detail.source || "手动"}</DialogDescription>
          </DialogHeader>
          <dl className="grid gap-1">
            <DetailRow label="主题" value={detail.title} />
            <DetailRow label="正文" value={detail.body || "—"} />
            <DetailRow label="来源" value={detail.source || "手动"} />
            <DetailRow
              label="生效状态"
              value={<Status value={detail.state} />}
            />
            <DetailRow label="创建时间" value={time(detail.created)} />
            <DetailRow label="整理时间" value={time(detail.updated)} />
          </dl>
        </DialogContent>
      </Dialog>
    )}
    </>
  );
}

function ForumPage({ data, mutate }: { data: GuardianData; mutate: Mutate }) {
  const [q, setQ] = useState("");
  const [selected, setSelected] = useState(0);
  const topics = data.topics.filter((t) =>
    [t.title, t.body, t.author].join(" ").toLowerCase().includes(q.toLowerCase()),
  );
  const paged = usePagination(topics, 20, `${data.networks.length}:${q}`);
  const current = data.topics.find((t) => t.id === selected);
  const replies = data.posts.filter((p) => p.topic_id === selected);
  return (
    <div className="grid gap-4">
      <Panel
        title="内网评估论坛"
        action={
          <Form
            title="发布主题"
            description="内网安全评估的独立讨论区，Agent 可通过论坛工具读取、发帖和回复；不会读取代码审计的项目论坛。"
            onSave={async (d) => {
              await mutate({
                kind: "forum_topics",
                action: "save",
                data: {
                  title: d.get("title"),
                  body: d.get("body"),
                  author: d.get("author") || "我",
                  pinned: false,
                  locked: false,
                },
              });
            }}
          >
            <Field label="主题">
              <Input name="title" required />
            </Field>
            <Field label="正文">
              <Textarea name="body" rows={6} />
            </Field>
            <Field label="发帖人">
              <Input name="author" defaultValue="我" />
            </Field>
          </Form>
        }
      >
        <div className="flex items-center gap-2">
          <Search className="size-4 text-muted-foreground" />
          <Input
            type="search"
            aria-label="搜索内网评估论坛"
            placeholder="搜索主题、正文或作者"
            value={q}
            onChange={(e) => setQ(e.target.value)}
          />
        </div>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>主题</TableHead>
              <TableHead>发帖人</TableHead>
              <TableHead>回复数</TableHead>
              <TableHead>最后活动</TableHead>
              <TableHead className="text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {!topics.length && (
              <TableRow>
                <TableCell
                  colSpan={5}
                  className="h-24 text-center text-muted-foreground"
                >
                  暂无主题
                </TableCell>
              </TableRow>
            )}
            {paged.rows.map((t) => (
              <TableRow
                key={t.id}
                className="cursor-pointer"
                data-state={selected === t.id ? "selected" : undefined}
                onClick={() => setSelected(t.id)}
              >
                <TableCell className="max-w-md whitespace-normal wrap-anywhere">
                  <div className="flex flex-wrap items-center gap-2">
                    {!!t.pinned && <Badge variant="outline">置顶</Badge>}
                    {!!t.locked && <Badge variant="outline">锁定</Badge>}
                    <span className="font-medium">{t.title}</span>
                  </div>
                  {!!t.body && (
                    <CardDescription className="line-clamp-2">
                      {t.body}
                    </CardDescription>
                  )}
                </TableCell>
                <TableCell>{t.author}</TableCell>
                <TableCell>{t.replies}</TableCell>
                <TableCell>{time(t.last_activity)}</TableCell>
                <TableCell onClick={(e) => e.stopPropagation()}>
                  <div className="ml-auto flex w-max items-center gap-1.5">
                    <Action
                      run={() =>
                        mutate({
                          kind: "forum_topics",
                          action: "pin",
                          id: t.id,
                          data: { pinned: !t.pinned },
                        })
                      }
                    >
                      {t.pinned ? "取消置顶" : "置顶"}
                    </Action>
                    <Action
                      run={() =>
                        mutate({
                          kind: "forum_topics",
                          action: "lock",
                          id: t.id,
                          data: { locked: !t.locked },
                        })
                      }
                    >
                      {t.locked ? "解锁" : "锁定"}
                    </Action>
                    <Form
                      title="删除主题？"
                      description="同时删除该主题下的全部回复。"
                      submit="确认删除"
                      trigger={
                        <Button
                          size="icon-sm"
                          variant="ghost"
                          aria-label={`删除主题 ${t.title}`}
                        >
                          <Trash2 />
                        </Button>
                      }
                      onSave={async () => {
                        await mutate({
                          kind: "forum_topics",
                          action: "delete",
                          id: t.id,
                        });
                        if (selected === t.id) setSelected(0);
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
        <Pagination
          page={paged.page}
          pages={paged.pages}
          total={paged.total}
          pageSize={paged.pageSize}
          onPage={paged.setPage}
        />
      </Panel>
      {current && (
        <Panel
          title={current.title}
          action={
            <Button
              size="sm"
              variant="outline"
              onClick={() => setSelected(0)}
            >
              关闭
            </Button>
          }
        >
          <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
            <span>{current.author}</span>
            <span>{time(current.created)}</span>
            {!!current.pinned && <Badge variant="outline">置顶</Badge>}
            {!!current.locked && <Badge variant="outline">锁定</Badge>}
          </div>
          {!!current.body && <ChatMarkdown text={current.body} />}
          <div className="grid gap-3 border-t pt-3">
            <CardTitle className="text-sm">回复（{replies.length}）</CardTitle>
            {!replies.length && (
              <Empty>暂无回复</Empty>
            )}
            {replies.map((p) => (
              <div key={p.id} className="grid gap-1 border-b pb-3">
                <div className="flex items-center justify-between gap-2 text-xs text-muted-foreground">
                  <span>
                    {p.author} · {time(p.created)}
                  </span>
                  <Form
                    title="删除回复？"
                    description="删除后不可恢复。"
                    submit="确认删除"
                    trigger={
                      <Button
                        size="icon-sm"
                        variant="ghost"
                        aria-label={`删除回复 ${p.id}`}
                      >
                        <Trash2 />
                      </Button>
                    }
                    onSave={async () => {
                      await mutate({
                        kind: "forum_posts",
                        action: "delete",
                        id: p.id,
                      });
                    }}
                  >
                    {null}
                  </Form>
                </div>
                <ChatMarkdown text={p.body} />
              </div>
            ))}
            {!current.locked ? (
              <Form
                title="回复主题"
                description="回复会追加到该主题。" 
                trigger={
                  <Button size="sm" variant="outline">
                    <Plus />
                    回复
                  </Button>
                }
                onSave={async (d) => {
                  await mutate({
                    kind: "forum_posts",
                    action: "save",
                    data: {
                      topic_id: current.id,
                      author: d.get("author") || "我",
                      body: d.get("body"),
                    },
                  });
                }}
              >
                <Field label="回复内容">
                  <Textarea name="body" required rows={4} />
                </Field>
                <Field label="回复人">
                  <Input name="author" defaultValue="我" />
                </Field>
              </Form>
            ) : (
              <FieldDescription>主题已锁定，不能继续回复。</FieldDescription>
            )}
          </div>
        </Panel>
      )}
    </div>
  );
}

export function useGuardianSummary(
  revision: number,
  enabled = true,
): { running: number; pending: number } {
  const { data } = useData<GuardianData>(
    enabled ? "guardian" : "",
    revision,
    10000,
  );
  return useMemo(() => {
    if (!enabled || !data) return { running: 0, pending: 0 };
    return {
      running: data.scan_tasks.filter(
        (t) => t.state === "running" || t.state === "queued",
      ).length,
      pending: data.approvals.filter((a) => a.status === "pending").length,
    };
  }, [data, revision, enabled]);
}

export default function Guardian({
  view,
  revision,
  refresh,
  select,
}: {
  view: (typeof guardianViews)[number];
  revision: number;
  refresh: Refresh;
  select: (id: number) => void;
}) {
  const { data, error } = useData<GuardianData>("guardian", revision, 5000);
  const [chosen, choose] = useState(() =>
    Number(localStorage.getItem("review-guardian-network") || 0),
  );
  if (!data) return <Loading error={error} />;
  const active = data.networks.some((n) => n.id === chosen)
    ? chosen
    : data.networks[0]?.id || 0;
  const scoped: GuardianData = {
    ...data,
    assets: data.assets.filter((r) => r.project_id === active),
    risks: data.risks.filter((r) => r.project_id === active),
    endpoints: data.endpoints.filter((r) => r.project_id === active),
    alerts: data.alerts.filter((r) => r.project_id === active),
    memory: data.memory.filter((r) => r.project_id === active),
    topics: data.topics.filter((r) => r.project_id === active),
    posts: data.posts.filter((r) => r.project_id === active),
    scan_tasks: data.scan_tasks.filter((r) => r.project_id === active),
    approvals: data.approvals.filter((r) => r.project_id === active),
  };
  const mutate: Mutate = async (body) => {
    const payload =
      body && typeof body === "object"
        ? { ...(body as Record<string, unknown>), project_id: active }
        : body;
    await api("guardian", payload);
    refresh();
  };
  const key = view[0];
  let content: ReactNode;
  if (key === "guardian-networks")
    content = <NetworksPage data={scoped} mutate={mutate} />;
  else if (key === "guardian-assets") content = <AssetsPage data={scoped} mutate={mutate} />;
  else if (key === "guardian-risk") content = <RisksPage key={active} data={scoped} mutate={mutate} />;
  else if (key === "guardian-approvals")
    content = <ApprovalsPage key={active} data={scoped} mutate={mutate} />;
  else if (key === "guardian-endpoints")
    content = <EndpointsPage data={scoped} mutate={mutate} />;
  else if (key === "guardian-tools")
    content = <ToolsPage data={data} mutate={mutate} />;
  else if (key === "guardian-tasks")
    content = <TasksPage data={scoped} select={select} refresh={refresh} />;
  else if (key === "guardian-memory")
    content = <MemoryPage data={scoped} mutate={mutate} />;
  else content = <ForumPage data={scoped} mutate={mutate} />;
  return (
    <>
      <div className="flex flex-wrap items-center gap-3">
        <h1 className="text-2xl font-semibold tracking-tight">{view[1]}</h1>
        {key !== "guardian-risk" && key !== "guardian-approvals" && <Badge variant="outline">独立空间</Badge>}
        {data.networks.length > 0 && (
          <Choice
            label="选择内网"
            className="max-w-60"
            value={String(active)}
            onValueChange={(value) => {
              const id = Number(value);
              choose(id);
              localStorage.setItem("review-guardian-network", String(id));
            }}
            options={data.networks.map((n) => [String(n.id), n.name])}
          />
        )}
      </div>
      {error && <Failure>{error}</Failure>}
      {content}
    </>
  );
}
