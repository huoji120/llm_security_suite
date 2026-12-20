import { useState } from "react";
import {
  ArrowDownUp,
  Check,
  Cloud,
  Cpu,
  Save,
  ShieldCheck,
  TestTubeDiagonal,
} from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardContent,
} from "@/components/ui/card";
import {
  Field as FormField,
  FieldContent,
  FieldLabel,
  FieldDescription,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  Item,
  ItemContent,
  ItemDescription,
  ItemMedia,
  ItemTitle,
} from "@/components/ui/item";
import { Separator } from "@/components/ui/separator";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { Choice, Field, Loading, Panel, Failure, useData } from "./common";
import { api, type Model } from "./api";

type Policy = {
  trigger: "threshold" | "overflow";
  compact_percent: number;
  trim_percent: number;
  trim_interval: number;
  first: "server" | "client";
  keep_rounds: number;
};
const path = "settings/context";
const methods = {
  server: {
    title: "服务端压缩",
    icon: Cloud,
    description: "调用 Responses 压缩接口。Chat 协议自动跳过。",
  },
  client: {
    title: "客户端总结",
    icon: Cpu,
    description: "工作台使用当前模型总结旧内容，不调用工具。",
  },
};
export default function ContextSettings({ models }: { models: Model[] }) {
  const { data, error } = useData<Policy>(path, 0);
  if (!data) return <Loading error={error} />;
  return <Editor initial={data} models={models} />;
}
function Editor({ initial, models }: { initial: Policy; models: Model[] }) {
  const [p, set] = useState(initial),
    [saved, confirm] = useState(false),
    [saving, wait] = useState(false),
    [error, fail] = useState("");
  const [selected, pick] = useState(""),
    [checking, check] = useState(false),
    [probe, hint] = useState("");
  const model = models.find((m) => String(m.id) === selected) || models[0];
  const window = model?.max_context_tokens || 0;
  const threshold = (pct: number) => Math.floor((window * pct) / 100);
  const preview = (pct: number) =>
    window && pct > 0 ? `${threshold(pct).toLocaleString()} Token` : "—";
  const thresholdMode = p.trigger === "threshold";
  const order =
    p.first === "server"
      ? (["server", "client"] as const)
      : (["client", "server"] as const);
  function change(patch: Partial<Policy>) {
    set({ ...p, ...patch });
    confirm(false);
    fail("");
    hint("");
  }
  async function test() {
    if (!model) return;
    check(true);
    hint("");
    try {
      const result = await api<{ supported: boolean | null }>(`${path}/probe`, {
        saved_id: model.id,
        threshold: threshold(p.compact_percent),
      });
      hint(
        result.supported === null
          ? "服务没有明确回显能力，不改变检测记录。"
          : result.supported
            ? "已确认支持内联压缩。"
            : "服务不支持内联压缩，将使用独立压缩接口或客户端总结。",
      );
    } catch (e) {
      hint(String(e));
    } finally {
      check(false);
    }
  }
  return (
    <form
      className="grid min-w-0 gap-5"
      onSubmit={async (e) => {
        e.preventDefault();
        wait(true);
        fail("");
        try {
          await api(path, p);
          confirm(true);
        } catch (e) {
          fail(String(e));
        } finally {
          wait(false);
        }
      }}
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <CardDescription>
          所有项目共用。保存后对新启动和续跑的任务生效。
        </CardDescription>
        <Button disabled={saving || checking}>
          {saving ? <Spinner /> : saved ? <Check /> : <Save />}
          {saved ? "已保存" : "保存设置"}
        </Button>
      </div>
      {error && <Failure>{error}</Failure>}
      <div className="grid min-w-0 grid-cols-1 items-start gap-5 xl:grid-cols-[minmax(0,1.35fr)_minmax(20rem,1fr)]">
        <div className="grid min-w-0 gap-5">
          <Panel
            title="上下文压缩"
            action={
              <Badge variant="secondary">
                {thresholdMode ? `${p.compact_percent}% 触发` : "仅超限时"}
              </Badge>
            }
          >
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="触发方式">
                <Choice
                  label="触发方式"
                  value={p.trigger}
                  onValueChange={(v) =>
                    change({ trigger: v as Policy["trigger"] })
                  }
                  options={[
                    ["threshold", "达到阈值或上下文超限"],
                    ["overflow", "仅上下文超限时"],
                  ]}
                />
              </Field>
              <Field label="压缩阈值（%）">
                <Input
                  name="compact_percent"
                  type="number"
                  required
                  disabled={!thresholdMode}
                  min={1}
                  max={99}
                  value={p.compact_percent || ""}
                  onChange={(e) =>
                    change({ compact_percent: Number(e.target.value) })
                  }
                />
              </Field>
            </div>
            <FieldDescription>
              工具批次完成后、下一次请求前检查。发生上下文超限时立即处理，不会因普通网络错误而丢弃历史。
            </FieldDescription>
            <Separator />
            <div className="flex items-center justify-between gap-2">
              <CardTitle className="text-sm">压缩优先级</CardTitle>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => change({ first: order[1] })}
              >
                <ArrowDownUp />
                调换顺序
              </Button>
            </div>
            {order.map((key, i) => {
              const m = methods[key];
              return (
                <Item key={key} variant={i ? "outline" : "muted"}>
                  <ItemMedia variant="icon">
                    <m.icon />
                  </ItemMedia>
                  <ItemContent>
                    <ItemTitle>{m.title}</ItemTitle>
                    <ItemDescription className="line-clamp-none">
                      {m.description}
                    </ItemDescription>
                  </ItemContent>
                  <Badge variant={i ? "secondary" : "default"}>
                    {i ? "失败后切换" : "优先"}
                  </Badge>
                </Item>
              );
            })}
            <FieldDescription>
              压缩请求也计入任务预算。两种方式均未缩短上下文时，保留原文或按下方规则裁剪。
            </FieldDescription>
          </Panel>
          <Panel
            title="自动裁剪"
            action={
              <Switch
                id="trim"
                aria-label="自动裁剪"
                checked={p.trim_percent !== 0}
                onCheckedChange={(v) =>
                  change({ trim_percent: v ? initial.trim_percent || 50 : 0 })
                }
              />
            }
          >
            {p.trim_percent !== 0 && (
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label="裁剪阈值（%）">
                  <Input
                    name="trim_percent"
                    type="number"
                    required
                    min={1}
                    max={99}
                    value={p.trim_percent > 0 ? p.trim_percent : ""}
                    onChange={(e) =>
                      change({ trim_percent: Number(e.target.value) || -1 })
                    }
                  />
                </Field>
                <Field label="再次检查间隔（窗口 %）">
                  <Input
                    name="trim_interval"
                    type="number"
                    required
                    min={1}
                    max={100}
                    value={p.trim_interval || ""}
                    onChange={(e) =>
                      change({ trim_interval: Number(e.target.value) })
                    }
                  />
                </Field>
              </div>
            )}
            <FieldDescription>
              先移除旧推理与调用参数，再按需缩短旧工具返回。没有可裁内容时跳过；上下文确实超限时会绕过间隔，且只用更短的请求重试。
            </FieldDescription>
            <FormField orientation="responsive">
              <FieldContent>
                <FieldLabel htmlFor="keep-rounds">保留最近完整轮次</FieldLabel>
                <FieldDescription>
                  一轮包含模型回答、推理及同批的所有工具调用和返回。
                </FieldDescription>
              </FieldContent>
              <Choice
                id="keep-rounds"
                label="保留最近完整轮次"
                value={String(p.keep_rounds)}
                onValueChange={(v) => change({ keep_rounds: Number(v) })}
                options={[1, 2, 3, 4].map((v) => [String(v), `${v} 轮`])}
              />
            </FormField>
          </Panel>
        </div>
        <div className="grid min-w-0 gap-5">
          <Card>
            <CardHeader>
              <CardTitle>策略预览</CardTitle>
              <CardDescription>
                按模型上下文窗口换算，不单独覆盖模型配置。
              </CardDescription>
            </CardHeader>
            <CardContent className="grid min-w-0 grid-cols-1 gap-4">
              {model ? (
                <>
                  <Choice
                    className="w-full"
                    label="预览模型"
                    disabled={checking}
                    value={String(model.id)}
                    onValueChange={(v) => {
                      pick(v);
                      hint("");
                    }}
                    options={models.map((m) => [String(m.id), m.name])}
                  />
                  {[
                    ["上下文窗口", preview(100)],
                    [
                      "压缩起点",
                      thresholdMode ? preview(p.compact_percent) : "超限时",
                    ],
                    [
                      "裁剪起点",
                      p.trim_percent ? preview(p.trim_percent) : "仅紧急裁剪",
                    ],
                    [
                      "再次检查",
                      p.trim_percent ? `新增 ${preview(p.trim_interval)}` : "—",
                    ],
                  ].map(([name, value]) => (
                    <div
                      className="flex flex-wrap items-center justify-between gap-1 text-sm"
                      key={name}
                    >
                      <CardDescription>{name}</CardDescription>
                      <span className="font-medium tabular-nums">{value}</span>
                    </div>
                  ))}
                  {model.protocol === "responses" ? (
                    <>
                      <Separator />
                      <Button
                        variant="outline"
                        type="button"
                        disabled={
                          checking ||
                          !model.ready ||
                          threshold(p.compact_percent) < 1 ||
                          threshold(p.compact_percent) >= window
                        }
                        onClick={test}
                      >
                        {checking ? <Spinner /> : <TestTubeDiagonal />}
                        探测内联压缩
                      </Button>
                      <FieldDescription>
                        独立测试请求最多输出 16
                        Token，可能计费。确认支持后，在服务端优先、按阈值触发时允许内联压缩。
                      </FieldDescription>
                      {probe && (
                        <FieldDescription role="status">
                          {probe}
                        </FieldDescription>
                      )}
                    </>
                  ) : (
                    <FieldDescription>
                      Chat Completions 使用客户端总结。
                    </FieldDescription>
                  )}
                </>
              ) : (
                <FieldDescription>
                  添加模型后可查看对应的 Token 阈值。
                </FieldDescription>
              )}
            </CardContent>
          </Card>
          <Alert>
            <ShieldCheck />
            <AlertTitle>始终保留原始提示词</AlertTitle>
            <AlertDescription>
              系统提示词、首条用户消息和最近 {p.keep_rounds}{" "}
              轮不会被截断。历史改写后先完整发送整理后的上下文，取得新 ID
              再恢复增量续接。
            </AlertDescription>
          </Alert>
        </div>
      </div>
    </form>
  );
}
