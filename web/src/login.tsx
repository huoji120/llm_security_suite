import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { ArrowRight, CodeXml, LockKeyhole, RefreshCw, UserRound } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { api } from "./api";
import { Failure, Field, Loading } from "./common";

async function passwordDigest(password: string) {
  const bytes = new TextEncoder().encode(password);
  const hash = await crypto.subtle.digest("SHA-256", bytes);
  return Array.from(new Uint8Array(hash), (b) => b.toString(16).padStart(2, "0")).join("");
}

export function SessionGate({ children, theme }: { children: ReactNode; theme: ReactNode }) {
  const [authenticated, setAuthenticated] = useState<boolean>();
  const [error, setError] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    api<{ authenticated: boolean }>("auth/session", undefined, controller.signal)
      .then((session) => setAuthenticated(session.authenticated))
      .catch((e) => { if (!controller.signal.aborted) setError(String(e)); });
    const signedOut = (event: StorageEvent) => {
      if (event.key === "desk-logout") setAuthenticated(false);
    };
    window.addEventListener("storage", signedOut);
    return () => {
      controller.abort();
      window.removeEventListener("storage", signedOut);
    };
  }, []);
  if (authenticated === undefined) return <Loading error={error} />;
  if (authenticated) return children;
  return (
    <main className="grid min-h-dvh place-items-center bg-muted/40 px-4 py-16 dark:bg-background">
      <div className="absolute top-4 right-5">{theme}</div>
      <div className="w-full max-w-[26rem] space-y-6">
        <div className="flex items-center justify-center gap-3 text-xl font-semibold tracking-tight">
          <span className="grid size-10 place-items-center rounded-lg bg-primary text-primary-foreground"><CodeXml /></span>
          Review Desk
        </div>
        <Card className="gap-6 py-7 shadow-sm">
          <CardHeader>
            <CardTitle className="text-xl">登录工作台</CardTitle>
            <CardDescription>使用管理员账号登录</CardDescription>
          </CardHeader>
          <CardContent><LoginForm onLogin={() => setAuthenticated(true)} /></CardContent>
        </Card>
      </div>
    </main>
  );
}

function LoginForm({ onLogin }: { onLogin: () => void }) {
  const [attempt, refresh] = useState(0);
  const [image, setImage] = useState<{ id: string; url: string }>();
  const [error, fail] = useState("");
  const [busy, wait] = useState(false);
  const [code, setCode] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    let url: string | undefined;
    async function load() {
      const res = await fetch("/api/auth/captcha", { signal: controller.signal });
      const id = res.headers.get("X-Captcha-ID");
      if (!res.ok || !id) throw Error(res.status === 429 ? "请求过多，请稍后重试" : "验证码加载失败");
      const blob = await res.blob();
      if (!controller.signal.aborted) {
        url = URL.createObjectURL(blob);
        setImage({ id, url });
      }
    }
    load().catch((e) => { if (!controller.signal.aborted) fail(String(e)); });
    return () => {
      controller.abort();
      if (url) URL.revokeObjectURL(url);
    };
  }, [attempt]);
  function reloadCaptcha() {
    setImage(undefined);
    setCode("");
    refresh((n) => n + 1);
  }
  async function submit(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    if (!image || busy) return;
    const data = new FormData(e.currentTarget);
    wait(true);
    fail("");
    try {
      await api("auth/login", {
        username: data.get("username"),
        password_sha256: await passwordDigest(String(data.get("password"))),
        id: image.id,
        code,
      });
      onLogin();
    } catch (e) {
      fail(e instanceof Error ? e.message : String(e));
      reloadCaptcha();
    } finally {
      wait(false);
    }
  }
  return (
    <form method="post" className="grid gap-5" onSubmit={submit}>
      <div className="relative">
        <Field label="用户名">
          <Input className="h-10 pl-10" name="username" autoComplete="username" required autoFocus />
        </Field>
        <UserRound className="pointer-events-none absolute bottom-3 left-3 size-4 text-muted-foreground" />
      </div>
      <div className="relative">
        <Field label="密码">
          <Input className="h-10 pl-10" name="password" type="password" autoComplete="current-password" required />
        </Field>
        <LockKeyhole className="pointer-events-none absolute bottom-3 left-3 size-4 text-muted-foreground" />
      </div>
      <div className="flex items-end gap-3">
        <Field label="图形验证码">
          <Input className="h-11" name="code" inputMode="numeric" autoComplete="off" required
            pattern="[0-9]{4}" maxLength={4} placeholder="4 位数字" value={code} onChange={(e) => setCode(e.target.value)} />
        </Field>
        <button type="button" className="flex h-11 shrink-0 cursor-pointer items-center gap-2 text-muted-foreground hover:text-primary"
          aria-label="刷新验证码" title="点击换一张" disabled={busy} onClick={() => { fail(""); reloadCaptcha(); }}>
          {image && <img className="rounded-md" width={132} height={44} src={image.url} alt="图形验证码" />}
          <RefreshCw className="size-4" />
        </button>
      </div>
      {error && <Failure>{error}</Failure>}
      <Button className="h-10" type="submit" disabled={!image || busy}>
        {busy ? "正在登录…" : "登录"}<ArrowRight />
      </Button>
    </form>
  );
}
