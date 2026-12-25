import {
  cloneElement,
  useId,
  useState,
  useEffect,
  type ReactElement,
  type ReactNode,
  type ComponentProps,
} from "react";
import {
  CalendarClock, CheckCircle2, ChevronLeft, ChevronRight, CircleAlert, CircleDashed,
  CirclePause, CircleX, Clock3, Inbox, Info, OctagonAlert, Plus, ShieldCheck,
  TriangleAlert, type LucideIcon,
} from "lucide-react";
import { Alert, AlertDescription } from "@/components/ui/alert";
import {
  Empty as EmptyState,
  EmptyHeader,
  EmptyDescription,
  EmptyMedia,
} from "@/components/ui/empty";
import {
  Field as FormField,
  FieldGroup,
  FieldLabel,
  FieldDescription,
} from "@/components/ui/field";
import {
  Select,
  SelectTrigger,
  SelectContent,
  SelectItem,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  CardAction,
} from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { api, labels, type Budget, type FindingCounts } from "./api";

export function useData<T>(path: string, revision: number, poll = 0) {
  const [record, set] = useState<{ path: string; data: T }>();
  const [error, fail] = useState("");
  useEffect(() => {
    let active = true,
      timer = 0;
    async function load() {
      try {
        const data = await api<T>(path);
        if (active) {
          set({ path, data });
          fail("");
        }
      } catch (e) {
        if (active) fail(String(e));
      } finally {
        if (active && poll) timer = window.setTimeout(load, poll);
      }
    }
    if (path) load();
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [path, revision, poll]);
  return { data: record?.path === path ? record.data : undefined, error };
}
export function Failure({ children }: { children: ReactNode }) {
  return (
    <Alert variant="destructive">
      <CircleAlert />
      <AlertDescription className="wrap-anywhere">{children}</AlertDescription>
    </Alert>
  );
}
export function Loading({ error }: { error?: string }) {
  return error ? (
    <Failure>{error}</Failure>
  ) : (
    <EmptyState>
      <Spinner />
      加载中
    </EmptyState>
  );
}
const severityTagStyle: Record<string, string> = {
  critical: "border-destructive/45 bg-destructive/15 text-destructive",
  high: "border-destructive/30 bg-destructive/10 text-destructive",
  medium: "border-amber-500/45 bg-amber-500/10 text-amber-700 dark:text-amber-300",
  low: "border-sky-500/45 bg-sky-500/10 text-sky-700 dark:text-sky-300",
  info: "border-border bg-muted text-muted-foreground",
};
const severityOrder = ["critical", "high", "medium", "low", "info"] as const;

export function FindingTags({
  counts,
  empty = "—",
}: {
  counts?: FindingCounts | null;
  empty?: string;
}) {
  const entries = severityOrder.filter((k) => (counts?.[k] || 0) > 0);
  if (!entries.length) {
    return <span className="text-xs text-muted-foreground">{empty}</span>;
  }
  return (
    <div
      className="flex flex-wrap items-center gap-1"
      title="不含已撤回和误报的漏洞"
    >
      {entries.map((k) => (
        <Badge
          key={k}
          variant="outline"
          className={`gap-1 px-1.5 py-0.5 text-[11px] font-medium tabular-nums ${severityTagStyle[k]}`}
        >
          <span className="size-1.5 shrink-0 bg-current" aria-hidden="true" />
          {labels[k]} {counts![k]}
        </Badge>
      ))}
    </div>
  );
}

const statusIcons: Record<string, LucideIcon> = {
  critical: OctagonAlert, high: TriangleAlert, medium: CircleAlert, low: Info,
  failed: CircleX, rejected: CircleX, paused: CirclePause, queued: CalendarClock,
  approved: ShieldCheck, confirmed: CheckCircle2, active: CheckCircle2,
  online: CheckCircle2, fixed: CheckCircle2, completed: CheckCircle2,
  pending: Clock3, waiting: Clock3, open: Clock3, budget: Clock3,
};

export function Status({ value, label }: { value: string; label?: string }) {
  const Icon = statusIcons[value] ?? CircleDashed;
  return (
    <Badge variant="outline" className="record-tag" data-tone={value}>
      {value === "running" ? <Spinner /> : <Icon aria-hidden="true" />}
      {label ?? labels[value] ?? value}
    </Badge>
  );
}
export function Panel({
  title,
  action,
  children,
}: {
  title: ReactNode;
  action?: ReactNode;
  children: ReactNode;
}) {
  return (
    <Card className="min-w-0">
      <CardHeader className="flex flex-wrap items-center justify-between gap-3">
        <CardTitle>{title}</CardTitle>
        {action && (
          <CardAction className="flex min-w-0 max-w-full flex-wrap items-center gap-2 self-center [&_button]:h-8">
            {action}
          </CardAction>
        )}
      </CardHeader>
      <CardContent className="grid min-w-0 grid-cols-1 gap-4">
        {children}
      </CardContent>
    </Card>
  );
}
export function Empty({ children }: { children: ReactNode }) {
  return (
    <EmptyState>
      <EmptyHeader>
        <EmptyMedia variant="icon">
          <Inbox />
        </EmptyMedia>
        <EmptyDescription>{children}</EmptyDescription>
      </EmptyHeader>
    </EmptyState>
  );
}
export function Field({
  label,
  children,
}: {
  label: string;
  children: ReactElement<{ id?: string }>;
}) {
  const id = useId();
  return (
    <FormField className="min-w-0">
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      {cloneElement(children, { id })}
    </FormField>
  );
}
export function Choice({
  options,
  label,
  id,
  placeholder,
  className,
  ...props
}: ComponentProps<typeof Select> & {
  options: readonly (readonly [string, string, boolean?])[];
  label: string;
  id?: string;
  placeholder?: string;
  className?: string;
}) {
  return (
    <Select {...props}>
      <SelectTrigger id={id} aria-label={label} className={className}>
        <SelectValue placeholder={placeholder || label} />
      </SelectTrigger>
      <SelectContent position="popper">
        {options.map(([value, name, disabled]) => (
          <SelectItem key={value} value={value} disabled={disabled}>
            {name}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}
export type Refresh = () => void;
export function Form({
  title,
  description,
  trigger,
  submit = "保存",
  wide = false,
  onSave,
  children,
}: {
  title: string;
  description: string;
  trigger?: ReactNode;
  submit?: string;
  wide?: boolean;
  onSave: (data: FormData) => Promise<void>;
  children: ReactNode;
}) {
  const [open, toggle] = useState(false),
    [error, fail] = useState(""),
    [busy, wait] = useState(false);
  return (
    <Dialog
      open={open}
      onOpenChange={(v) => {
        if (!busy) {
          toggle(v);
          fail("");
        }
      }}
    >
      <DialogTrigger asChild>
        {trigger || (
          <Button>
            <Plus />
            {title}
          </Button>
        )}
      </DialogTrigger>
      <DialogContent
        className={
          wide
            ? "flex max-h-[94dvh] flex-col gap-0 overflow-clip p-0 sm:max-w-[min(94vw,58rem)]"
            : "max-h-[92dvh] overflow-y-auto"
        }
      >
        <DialogHeader
          className={wide ? "border-b px-6 py-4 pr-12 text-left" : undefined}
        >
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>
        <form
          className={wide ? "flex min-h-0 flex-col" : "grid min-w-0 gap-6"}
          onSubmit={async (e) => {
            e.preventDefault();
            if (busy) return;
            wait(true);
            fail("");
            try {
              await onSave(new FormData(e.currentTarget));
              toggle(false);
            } catch (err) {
              fail(String(err));
            } finally {
              wait(false);
            }
          }}
        >
          <FieldGroup
            className={
              wide
                ? "relative min-h-0 overflow-y-auto [scrollbar-width:thin]"
                : "gap-5"
            }
          >
            {children}
          </FieldGroup>
          {error && <Failure>{error}</Failure>}
          <DialogFooter
            className={
              wide
                ? "shrink-0 flex-row justify-end border-t px-6 py-3"
                : undefined
            }
          >
            <Button
              type="button"
              variant="outline"
              disabled={busy}
              onClick={() => toggle(false)}
            >
              取消
            </Button>
            <Button disabled={busy}>
              {busy && <Spinner />}
              {submit}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
export function Action({
  children,
  run,
  danger = false,
}: {
  children: ReactNode;
  run: () => Promise<void>;
  danger?: boolean;
}) {
  const [busy, set] = useState(false);
  const [error, fail] = useState("");
  return (
    <>
      <Button
        size="sm"
        disabled={busy}
        variant={danger ? "destructive" : "outline"}
        onClick={async () => {
          set(true);
          try {
            await run();
          } catch (e) {
            fail(String(e));
          } finally {
            set(false);
          }
        }}
      >
        {busy && <Spinner />}
        {children}
      </Button>
      <Dialog open={!!error} onOpenChange={() => fail("")}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>操作失败</DialogTitle>
            <DialogDescription>{error}</DialogDescription>
          </DialogHeader>
        </DialogContent>
      </Dialog>
    </>
  );
}
export function usePagination<T>(rows: T[], pageSize = 20, resetKey?: unknown) {
  const [page, setPage] = useState(1);
  const pages = Math.max(1, Math.ceil(rows.length / pageSize));
  const current = Math.min(page, pages);
  useEffect(() => setPage(1), [resetKey, pageSize, rows.length]);
  return {
    rows: rows.slice((current - 1) * pageSize, current * pageSize),
    page: current,
    pages,
    pageSize,
    total: rows.length,
    setPage,
  };
}

export function Pagination({
  page,
  pages,
  total,
  pageSize,
  onPage,
}: {
  page: number;
  pages: number;
  total: number;
  pageSize: number;
  onPage: (page: number) => void;
}) {
  if (!total) return null;
  const from = total ? (page - 1) * pageSize + 1 : 0;
  const to = Math.min(page * pageSize, total);
  return (
    <div className="flex flex-wrap items-center justify-between gap-2 text-sm text-muted-foreground">
      <span>
        共 {total} 条，第 {from}-{to} 条 · 第 {page} / {pages} 页
      </span>
      <div className="flex items-center gap-2">
        <Button
          size="sm"
          variant="outline"
          disabled={page <= 1}
          onClick={() => onPage(page - 1)}
        >
          <ChevronLeft />
          上一页
        </Button>
        <Button
          size="sm"
          variant="outline"
          disabled={page >= pages}
          onClick={() => onPage(page + 1)}
        >
          下一页
          <ChevronRight />
        </Button>
      </div>
    </div>
  );
}

export function BudgetFields({ budget }: { budget?: Budget }) {
  return (
    <>
      <div className="grid gap-4 sm:grid-cols-3">
        <Field label="分钟上限">
          <Input
            name="minutes"
            type="number"
            required
            min={0}
            max={1440}
            defaultValue={budget?.minutes ?? 30}
          />
        </Field>
        <Field label="Token 上限">
          <Input
            name="tokens"
            type="number"
            required
            min={0}
            max={1000000000}
            defaultValue={budget?.tokens ?? 100000}
          />
        </Field>
        <Field label="工具调用次数上限">
          <Input
            name="calls"
            type="number"
            required
            min={0}
            max={1000000000}
            defaultValue={budget?.calls ?? 10000}
          />
        </Field>
      </div>
      <FieldDescription>
        主 Agent 与全部子 Agent 共享三项预算；达到任一非零上限即停止。填 0
        表示该项不限；三项都为 0 时需手动停止，模型调用会持续计费。是否无限审计由任务的「无限模式」控制。
      </FieldDescription>
    </>
  );
}
