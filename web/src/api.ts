// Strip the obsolete token from bookmarked URLs without using it.
if (/^#[0-9a-f]{64}$/.test(location.hash)) {
  history.replaceState(null, "", location.pathname + location.search);
}
export async function api<T>(
  path: string,
  body?: unknown,
  signal?: AbortSignal,
): Promise<T> {
  const res = await fetch("/api/" + path, {
    signal,
    method: body === undefined ? "GET" : "POST",
    headers: {
      "Content-Type": "application/json",
    },
    body: JSON.stringify(body),
  });
  if (res.status === 401 && !path.startsWith("auth/")) {
    location.reload();
    throw Error("登录已过期");
  }
  const data = await res.json();
  if (!res.ok) throw Error(data.error || "请求失败");
  return data;
}
export type Model = {
  id: number;
  name: string;
  model: string;
  endpoint: string;
  protocol: string;
  effort: string;
  stream: number;
  continuation: number;
  ready: boolean;
  key_env: string;
  max_output_tokens: number;
  max_context_tokens: number;
  temperature: number;
  top_p: number;
};
export type Budget = {
  model_id: number;
  agents: number;
  minutes: number;
  tokens: number;
  calls: number;
};
export type Project = Budget & {
  calls_limit: number;
  infinite: number;
  schedule_minutes: number;
  next_schedule: number;
  schedule_error: string;
  auto_update: number;
  directory: number;
  agent_models: number[];
  client_id: number | null;
  client_name: string | null;
  source_type: "git" | "local" | "network";
  online: number;
  id: number;
  name: string;
  source: string;
  branch: string;
  interval: number;
  cursor: string;
  sync_error: string;
  ci: number;
  busy: number;
  unresolved: number;
  total: number;
};
export type FindingCounts = Partial<
  Record<"critical" | "high" | "medium" | "low" | "info", number>
>;
export type Task = Budget & {
  infinite: number;
  session_hash?: string;
  source_type: "git" | "local" | "network";
  client_id: number | null;
  id: number;
  project_id: number;
  module: string;
  kind: string;
  sha: string;
  origin: string;
  state: string;
  used: number;
  calls_limit: number;
  calls_used: number;
  created: number;
  detail: string;
  prompt_id: number;
  started: number;
  finished: number;
  finding_counts?: FindingCounts;
};
export type State = {
  projects: Project[];
  models: Model[];
  tasks: Task[];
  counts: { state: string; count: number }[];
  modules: Record<string, { name: string; kinds: Record<string, string> }>;
};
export type Note = {
  path?: string;
  hash?: string;
  source_count?: number;
  automatic?: number;
  id: number;
  kind: string;
  title: string;
  body: string;
  source?: number;
  state: string;
  score?: number;
  created: number;
};
export type Prompt = {
  id: number;
  body: string;
  origin: string;
  scope: string;
  created: number;
};
export type Finding = {
  id: number;
  title: string;
  state: string;
  severity: string;
  path: string;
  line: number;
  evidence: string;
  recommendation: string;
  impact: string;
  cwe: string;
  cause?: string;
  chain?: string;
  author_task?: number | null;
  author_member?: string;
  review_decision?: string;
  review_reason?: string;
  duplicate_of?: number;
  withdrawn_reason?: string;
  withdrawn_at?: number | null;
  source?: string;
  related_ids?: number[];
  exploit?: string;
};
export type Post = {
  presence?:
    | "running"
    | "waiting"
    | "offline"
    | "ended"
    | "cancelled"
    | "paused"
    | "failed"
    | "queued"
    | "budget"
    | "interrupted";
  board_id: number;
  nickname?: string;
  locked: number;
  task_id: number | null;
  pinned_by?: string;
  id: number;
  author: string;
  title: string;
  body: string;
  created: number;
  parent?: number;
};
export type Detail = {
  task: Task[];
  project_name?: string;
  calls: { id: number; author: string; tool: string; call_id: string }[];
  members: {
    name: string;
    nickname?: string;
    state: string;
    completed: number;
    model?: string;
  }[];
  recommendations: Note[];
};
export const time = (n: number) =>
  new Date(n * 1000).toLocaleString("zh-CN", {
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
  });
export const numbers = (data: FormData) =>
  Object.fromEntries(
    ["minutes", "tokens", "calls"].map((k) => [k, Number(data.get(k))]),
  );
export const labels: Record<string, string> = {
  queued: "排队中",
  waiting: "等待中",
  history: "历史快照",
  running: "运行中",
  paused: "已暂停",
  failed: "失败",
  completed: "已完成",
  cancelled: "已取消",
  online: "在线",
  offline: "离线",
  disabled: "已停用",
  scheduled: "定时",
  continuous: "持续",
  risk: "风险",
  service: "服务",
  other: "其他",
  budget: "预算耗尽",
  interrupted: "已中断",
  active: "已启用",
  pending: "待审核",
  withdrawn: "已撤回",
  archived: "已归档",
  ci: "CI",
  manual: "手动",
  schedule: "定时",
  critical: "严重",
  high: "高危",
  medium: "中危",
  low: "低危",
  info: "提示",
  memory: "记忆",
  skill: "技能",
  open: "待处理",
  fixed: "已修复",
  dismissed: "误报",
  accepted: "接受风险",
  snapshot: "项目快照",
  commit: "提交增量",
};
