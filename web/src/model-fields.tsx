import { useEffect, useRef, useState } from "react";
import {
  Check,
  CloudDownload,
  Database,
  KeyRound,
  RefreshCw,
  SlidersHorizontal,
  FlaskConical,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Badge } from "@/components/ui/badge";
import {
  Field as FormField,
  FieldContent,
  FieldDescription,
  FieldLabel,
} from "@/components/ui/field";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group";
import { api, type Model } from "./api";
import { Field, Choice, Failure } from "./common";

const fields = [
  ["max_output_tokens", "最大输出 Token", 1, 1048576],
  ["max_context_tokens", "上下文窗口", 1, 1073741824],
  ["temperature", "Temperature", 0, 2],
  ["top_p", "Top P", 0.000001, 1],
] as const;
const efforts = ["minimal", "low", "medium", "high", "xhigh", "max"];
type NumericField = (typeof fields)[number][0];
type Parameters = Partial<Pick<Model, NumericField | "effort">> & {
  continuation?: boolean;
};
type Entry = Parameters & { id: string };
type Catalog = { endpoint: string; models: Entry[] };

export function readParameters(data: FormData) {
  if (data.has("discovering")) throw Error("请等待模型参数读取完成");
  const values = Object.fromEntries(
    fields.map(([key]) => [key, Number(data.get(key))]),
  );
  return {
    ...values,
    effort: data.get("effort"),
    stream: data.has("stream"),
    continuation: data.has("continuation"),
  };
}

function isDeepSeek(model: string, endpoint: string) {
  if (/deepseek/i.test(model)) return true;
  if (!URL.canParse(endpoint)) return false;
  return /(^|\.)deepseek\.com$/i.test(new URL(endpoint).hostname);
}
function capacityLabel(value: number) {
  if (value >= 1048576 && value % 1048576 === 0) return `${value / 1048576}M`;
  if (value >= 1024 && value % 1024 === 0) return `${value / 1024}K`;
  return "Token";
}

function ModelTest({ saved, disabled }: { saved?: Model; disabled: boolean }) {
  const [running, wait] = useState(false);
  const [result, report] = useState("");
  const [error, fail] = useState("");
  const active = useRef<AbortController | null>(null);
  useEffect(() => () => active.current?.abort(), []);
  async function test(form: HTMLFormElement) {
    if (!form.reportValidity() || running) return;
    const controller = new AbortController();
    active.current = controller;
    wait(true);
    report("");
    fail("");
    try {
      const d = new FormData(form);
      const { continuation: _, ...params } = readParameters(d);
      const connection = saved
        ? { saved_id: saved.id }
        : {
            endpoint: d.get("endpoint"),
            key: d.get("key"),
            model: d.get("model"),
            protocol: d.get("protocol"),
          };
      const v = await api<{
        elapsed_ms: number;
        tokens: number;
        estimated: boolean;
      }>("models/test", { ...connection, ...params }, controller.signal);
      if (!controller.signal.aborted)
        report(
          `工具调用成功 · ${v.elapsed_ms.toLocaleString()} ms · ${v.estimated ? "≈" : ""}${v.tokens.toLocaleString()} Token`,
        );
    } catch (e) {
      if (!controller.signal.aborted)
        fail(e instanceof Error ? e.message : "测试未完成");
    } finally {
      if (!controller.signal.aborted) wait(false);
    }
  }
  return (
    <div className="grid gap-2">
      <div className="flex items-center gap-3">
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={disabled || running}
          onClick={(e) => void test(e.currentTarget.form!)}
        >
          {running ? <Spinner /> : result ? <Check /> : <FlaskConical />}
          {running ? "测试中" : "测试模型"}
        </Button>
        <FieldDescription
          role="status"
          className={result ? "text-xs text-primary" : "text-xs"}
        >
          {result ||
            (running
              ? "等待模型返回原生工具调用…"
              : "单次请求，最多输出 512 Token，可能计费。")}
        </FieldDescription>
      </div>
      {error && <Failure>{error}</Failure>}
    </div>
  );
}

type Connection = {
  saved?: Model;
  detected: Parameters;
  model: string;
  endpoint: string;
};
function Settings({
  saved,
  detected,
  model,
  endpoint,
  protocol,
  busy,
  connected,
}: Connection & { protocol: string; busy: boolean; connected: boolean }) {
  const [stream, setStream] = useState(saved ? !!saved.stream : true);
  const [continuing, setContinuing] = useState<boolean>();
  const [edits, edit] = useState<Partial<Record<NumericField, string>>>({});
  const [effort, setEffort] = useState(
    detected.effort || saved?.effort || "high",
  );
  const deepseek = isDeepSeek(model, endpoint);
  const fallback = deepseek ? 1024 * 1024 : 500 * 1024;
  const window =
    detected.max_context_tokens || saved?.max_context_tokens || fallback;
  const windowSize = Number(edits.max_context_tokens ?? window);
  const values = {
    max_context_tokens: window,
    max_output_tokens:
      detected.max_output_tokens ??
      saved?.max_output_tokens ??
      Math.min(32 * 1024, windowSize || window),
    temperature: detected.temperature ?? saved?.temperature ?? 1,
    top_p: detected.top_p ?? saved?.top_p ?? 1,
  };
  const official =
    /^https:\/\/api\.openai\.com(?:\/v1(?:\/(?:responses|models))?)?\/?$/i.test(
      endpoint.trim(),
    );
  const continuation = saved
    ? !!saved.continuation
    : (detected.continuation ?? official);
  const preset =
    fields.some(([k]) => detected[k] !== undefined) || detected.effort
      ? "已读取服务参数"
      : saved
        ? "已保存的参数"
        : deepseek
          ? "DeepSeek 默认值"
          : "默认参数";
  return (
    <div className="grid min-w-0 content-start gap-5">
      <div className="flex items-center justify-between gap-2">
        <h3 className="flex items-center gap-2 text-sm font-semibold">
          <SlidersHorizontal className="size-4 text-primary" />
          生成参数
        </h3>
        <Badge variant="secondary">{busy ? "读取中" : preset}</Badge>
      </div>
      <div className="grid grid-cols-2 gap-4">
        {fields.map(([k, title, min, max]) => {
          const value = edits[k] ?? String(values[k]);
          const automatic = edits[k] === undefined && detected[k] !== undefined;
          return (
            <FormField key={k} className="min-w-0 gap-2">
              <FieldLabel
                htmlFor={k}
                className="w-full flex-wrap justify-between gap-1 text-xs"
              >
                {title}
                {automatic && <span className="text-primary">自动</span>}
              </FieldLabel>
              <div className="relative">
                <Input
                  id={k}
                  name={k}
                  type="number"
                  className={min === 1 ? "pr-14 tabular-nums" : "tabular-nums"}
                  readOnly={busy}
                  required
                  min={min}
                  max={max}
                  step={min === 1 ? 1 : "any"}
                  value={value}
                  onChange={(e) => edit({ ...edits, [k]: e.target.value })}
                />
                {min === 1 && (
                  <span className="pointer-events-none absolute inset-y-0 right-3 flex items-center text-xs text-muted-foreground">
                    {capacityLabel(Number(value))}
                  </span>
                )}
              </div>
            </FormField>
          );
        })}
      </div>
      <FormField className="gap-2">
        <FieldLabel id="effort-title">推理强度</FieldLabel>
        <ToggleGroup
          type="single"
          spacing={1}
          aria-labelledby="effort-title"
          className="grid w-full grid-cols-3 rounded-lg bg-muted p-1 sm:grid-cols-6"
          size="sm"
          value={effort}
          disabled={busy}
          onValueChange={(v) => {
            if (v) setEffort(v);
          }}
        >
          {efforts.map((v) => (
            <ToggleGroupItem
              key={v}
              value={v}
              className="h-8 w-full px-1 text-xs text-muted-foreground data-[state=on]:bg-card data-[state=on]:text-primary data-[state=on]:shadow-sm"
            >
              {v}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
        <input type="hidden" name="effort" value={effort} />
      </FormField>
      <Separator />
      <FormField orientation="horizontal">
        <FieldContent>
          <FieldLabel htmlFor="stream">流式响应</FieldLabel>
          <FieldDescription className="text-xs">
            使用 SSE 实时接收生成结果
          </FieldDescription>
        </FieldContent>
        <Switch
          id="stream"
          name="stream"
          checked={stream}
          onCheckedChange={setStream}
        />
      </FormField>
      {protocol === "responses" && (
        <>
          <FormField orientation="horizontal">
            <FieldContent>
              <FieldLabel htmlFor="continuation">增量续接</FieldLabel>
              <FieldDescription className="text-xs">
                {detected.continuation !== undefined
                  ? `服务声明${detected.continuation ? "支持" : "不支持"}。`
                  : official
                    ? "官方接口默认开启。"
                    : "按服务能力开启。"}
                使用 previous_response_id。
              </FieldDescription>
            </FieldContent>
            <Switch
              id="continuation"
              name="continuation"
              checked={continuing ?? continuation}
              onCheckedChange={setContinuing}
            />
          </FormField>
        </>
      )}
      <ModelTest
        key={JSON.stringify([
          protocol,
          stream,
          continuing,
          effort,
          edits,
          busy,
        ])}
        saved={saved}
        disabled={busy || !connected || !model.trim()}
      />
    </div>
  );
}

// Mounted inside DialogContent: dismissing the form releases credentials and pending requests.
export function ModelFields({ saved }: { saved?: Model }) {
  const [endpoint, setEndpoint] = useState(saved?.endpoint || "");
  const [key, setKey] = useState("");
  const [protocol, setProtocol] = useState(saved?.protocol || "responses");
  const [catalog, setCatalog] = useState<Entry[]>([]);
  const [selected, select] = useState(saved?.model || "");
  const [manual, setManual] = useState(false);
  const [name, setName] = useState("");
  const [search, filter] = useState("");
  const [detected, setDetected] = useState<Parameters>({});
  const [message, report] = useState("");
  const [error, fail] = useState("");
  const [busy, wait] = useState(false);
  const active = useRef<AbortController | null>(null);
  useEffect(() => () => active.current?.abort(), []);
  function reset() {
    changeID("");
    setCatalog([]);
    setManual(false);
    filter("");
  }
  function changeID(id: string) {
    active.current?.abort();
    wait(false);
    select(id);
    setDetected({});
    report("");
    fail("");
  }
  async function discover(choice?: Entry) {
    active.current?.abort();
    const controller = new AbortController();
    active.current = controller;
    const current = () => !controller.signal.aborted;
    const query = (model?: string) =>
      api<Catalog>(
        "models/discover",
        saved
          ? { saved_id: saved.id, model }
          : { endpoint: endpoint.trim(), key: key.trim(), model },
        controller.signal,
      );
    fail("");
    report("");
    wait(true);
    try {
      let entry = choice;
      if (!entry) {
        const result = await query();
        if (!current()) return;
        setCatalog(result.models);
        setManual(false);
        filter("");
        if (!saved) setEndpoint(result.endpoint);
        entry =
          result.models.find((v) => v.id === selected) ||
          (result.models.length === 1 && !saved ? result.models[0] : undefined);
        if (!entry && !saved) {
          select("");
          setDetected({});
          return;
        }
      }
      const id = entry?.id || saved!.model;
      if (!saved) select(id);
      let metadata: Parameters = entry || {};
      if (
        fields.some(([k]) => metadata[k] === undefined) ||
        !metadata.effort ||
        metadata.continuation === undefined
      ) {
        try {
          const detail = await query(id);
          if (!current()) return;
          metadata = { ...metadata, ...detail.models[0] };
        } catch {
          if (!current()) return;
        }
      }
      setDetected(metadata);
      const count =
        fields.filter(([k]) => metadata[k] !== undefined).length +
        Number(!!metadata.effort);
      report(
        count
          ? `已从服务读取 ${count} 项参数，可继续调整。`
          : "服务未上报参数，请核对默认值。",
      );
    } catch (e) {
      if (current()) {
        if (saved) {
          try {
            const detail = await query(saved.model);
            if (current()) {
              setDetected(detail.models[0]);
              report("已读取单模型详情。");
            }
            return;
          } catch {
            if (!current()) return;
          }
        }
        if (!saved) setManual(true);
        fail(`${String(e)}。可手动填写。`);
      }
    } finally {
      if (current()) wait(false);
    }
  }
  const modeManual = manual || !catalog.length;
  const connected = !!endpoint.trim() && !!key.trim();
  const searchTerm = search.trim().toLowerCase();
  const matches = searchTerm
    ? catalog.filter((m) => m.id.toLowerCase().includes(searchTerm))
    : catalog;
  const settings = (
    <Settings
      key={JSON.stringify([selected, detected])}
      saved={saved}
      model={selected}
      endpoint={endpoint}
      connected={saved ? saved.ready : connected}
      detected={detected}
      protocol={protocol}
      busy={busy}
    />
  );
  const status = (
    <>
      {busy && <input type="hidden" name="discovering" value="1" />}
      {error && <Failure>{error}</Failure>}
      {message && (
        <FieldDescription role="status" className="text-xs">
          {message}
        </FieldDescription>
      )}
    </>
  );
  if (saved)
    return (
      <>
        <Button
          type="button"
          variant="outline"
          disabled={busy}
          onClick={() => discover()}
        >
          {busy ? <Spinner /> : <RefreshCw />}重新读取参数
        </Button>
        {status}
        {settings}
      </>
    );
  return (
    <div className="grid min-w-0 md:grid-cols-[minmax(0,0.92fr)_minmax(0,1.08fr)]">
      <div className="grid min-w-0 grid-cols-1 content-start gap-3.5 border-b bg-muted/30 p-5 md:border-r md:border-b-0 md:px-6">
        <h3 className="flex items-center gap-2 text-sm font-semibold">
          <Database className="size-4 text-primary" />
          服务连接
        </h3>
        <Field label="API Base URL">
          <Input
            type="url"
            name="endpoint"
            required
            value={endpoint}
            placeholder="https://api.openai.com/v1"
            onChange={(e) => {
              reset();
              setEndpoint(e.target.value);
            }}
          />
        </Field>
        <FormField className="gap-2">
          <div className="flex flex-wrap items-center justify-between gap-1">
            <FieldLabel htmlFor="model-key">API Key</FieldLabel>
            <FieldDescription className="flex items-center gap-1 text-xs">
              <KeyRound className="size-3" />
              明文存入服务端 SQLite
            </FieldDescription>
          </div>
          <Input
            id="model-key"
            type="password"
            autoComplete="off"
            name="key"
            required
            value={key}
            onChange={(e) => {
              reset();
              setKey(e.target.value);
            }}
            placeholder="输入服务密钥"
          />
        </FormField>
        <div className="grid grid-cols-2 items-end gap-3">
          <Field label="接口协议">
            <Choice
              label="接口协议"
              name="protocol"
              value={protocol}
              onValueChange={setProtocol}
              options={[
                ["responses", "Responses"],
                ["chat", "Chat Completions"],
              ]}
            />
          </Field>
          <Field label="显示名称">
            <Input
              name="name"
              value={name}
              placeholder={selected || "默认使用模型 ID"}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
        </div>
        <Separator />
        <div className="grid min-w-0 gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <FieldLabel className="mr-auto" htmlFor="model-id">
              模型 ID{" "}
              {catalog.length > 0 && (
                <Badge variant="secondary">{catalog.length}</Badge>
              )}
            </FieldLabel>
            {catalog.length > 0 && (
              <Button
                type="button"
                variant="link"
                size="sm"
                className="h-auto p-0 text-xs"
                disabled={busy}
                onClick={() => {
                  changeID("");
                  filter("");
                  setManual(!manual);
                }}
              >
                {manual ? "返回列表" : "手动填写"}
              </Button>
            )}
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={busy || !connected}
              onClick={() => discover()}
            >
              {busy ? <Spinner /> : <CloudDownload />}拉取模型
            </Button>
          </div>
          {modeManual ? (
            <div className="flex gap-2">
              <Input
                id="model-id"
                name="model"
                value={selected}
                onChange={(e) => changeID(e.target.value)}
                placeholder="手动填写，或从服务拉取"
                required
              />
              {selected.trim() && (
                <Button
                  variant="outline"
                  size="icon"
                  type="button"
                  aria-label="读取该模型参数"
                  title="读取该模型参数"
                  disabled={!connected || busy}
                  onClick={() => discover({ id: selected.trim() })}
                >
                  <RefreshCw />
                </Button>
              )}
            </div>
          ) : (
            <>
              <input type="hidden" name="model" value={selected} />
              <Input
                type="search"
                id="model-id"
                aria-label="搜索模型"
                placeholder="搜索模型 ID"
                value={search}
                onChange={(e) => filter(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter") {
                    e.preventDefault();
                    if (matches.length === 1) void discover(matches[0]);
                  }
                }}
              />
              <ScrollArea className="h-28 min-w-0 rounded-md border bg-card p-1 [&_[data-slot=scroll-area-viewport]>div]:block!">
                {matches.slice(0, 100).map((m) => (
                  <Button
                    key={m.id}
                    type="button"
                    title={m.id}
                    variant="ghost"
                    size="sm"
                    aria-pressed={m.id === selected}
                    className="w-full justify-start gap-2 font-normal aria-pressed:bg-primary/10 aria-pressed:text-primary"
                    onClick={() => discover(m)}
                  >
                    <span className="truncate">{m.id}</span>
                    {m.id === selected && <Check className="ml-auto" />}
                  </Button>
                ))}
                {matches.length === 0 && (
                  <FieldDescription className="p-2">
                    没有匹配的模型
                  </FieldDescription>
                )}
                {matches.length > 100 && (
                  <FieldDescription className="p-2">
                    显示前 100 项，请输入关键词缩小范围。
                  </FieldDescription>
                )}
              </ScrollArea>
            </>
          )}
          {status}
        </div>
      </div>
      <div className="min-w-0 p-5 md:px-6">{settings}</div>
    </div>
  );
}
