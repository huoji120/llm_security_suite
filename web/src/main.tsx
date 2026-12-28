import { useLayoutEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import {
  ArrowRight,
  Activity,
  CircleDashed,
  GitPullRequest,
  History,
  BookOpen,
  Boxes,
  BrainCircuit,
  CheckCircle2,
  ChevronDown,
  ClipboardList,
  CodeXml,
  FileSliders,
  FolderGit2,
  LayoutDashboard,
  LogOut,
  MessagesSquare,
  Monitor,
  Moon,
  Power,
  Settings2,
  SlidersHorizontal,
  ShieldAlert,
  ShieldCheck,
  ShieldHalf,
  Sun,
  Workflow,
} from "lucide-react";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarInset,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarProvider,
  SidebarSeparator,
  SidebarTrigger,
  useSidebar,
} from "@/components/ui/sidebar";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "@/components/ui/breadcrumb";
import {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
} from "@/components/ui/dropdown-menu";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Separator } from "@/components/ui/separator";
import { Badge } from "@/components/ui/badge";
import {
  Item,
  ItemActions,
  ItemContent,
  ItemTitle,
  ItemDescription,
  ItemMedia,
  ItemGroup,
  ItemSeparator,
} from "@/components/ui/item";
import { Progress } from "@/components/ui/progress";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  Choice,
  Failure,
  Loading,
  Status,
  useData,
  type Refresh,
} from "./common";
import {
  Models,
  NewModel,
  NewProject,
  NewTask,
  Projects,
  Prompts,
} from "./setup";
import { Findings, TaskList, TaskPage } from "./workspace";
import { Skills } from "./skills";
import { ProjectForum } from "./project-forum";
import Clients from "./clients";
import { SessionGate } from "./login";
import { Sessions } from "./sessions";
import ContextSettings from "./context-settings";
import Memory from "./memory";
import PythonTools from "./python-tools";
import { api, labels, time, type State } from "./api";
import "./style.css";

import Guardian, { guardianViews, useGuardianSummary } from "./guardian";

const modules = [
  {
    name: "代码安全审计",
    icon: ShieldCheck,
    links: [
      ["home", "工作台", LayoutDashboard],
      ["projects", "项目", FolderGit2],
      ["tasks", "扫描任务", ClipboardList],
      ["sessions", "会话管理", History],
      ["forum", "项目论坛", MessagesSquare],
      ["findings", "漏洞管理", ShieldAlert],
      ["memory", "全局记忆", BrainCircuit],
      ["python-tools", "自建工具", Workflow],
      ["skill", "技能库", BookOpen],
    ],
  },
  { name: "内网安全评估", icon: ShieldHalf, links: guardianViews },
] as const;
const shared = {
  name: "公共设置",
  icon: Settings2,
  links: [
    ["settings", "系统设置", SlidersHorizontal],
    ["clients", "客户端管理", Monitor],
    ["models", "模型服务", Boxes],
    ["prompts", "系统提示词", FileSliders],
  ],
} as const;
const sections = [...modules, shared];
function sectionFor(page: string) {
  return (
    modules.find((group) => group.links.some(([key]) => key === page)) ?? shared
  );
}

type Navigate = (project: number, page: string) => void;
function Navigation({
  page,
  open,
  running,
  guardianRunning = 0,
  guardianPending = 0,
}: {
  page: string;
  open: Navigate;
  running: number;
  guardianRunning?: number;
  guardianPending?: number;
}) {
  const { setOpenMobile, isMobile } = useSidebar();
  const [error, fail] = useState("");
  const [busy, setBusy] = useState(false);
  function navigate(view: string) {
    setOpenMobile(false);
    open(0, view);
  }
  async function exit(shutdown: boolean) {
    setBusy(true);
    fail("");
    try {
      await api(shutdown ? "shutdown" : "auth/logout", {});
      localStorage.setItem("desk-logout", String(Date.now()));
      if (shutdown) location.replace("about:blank");
      else location.reload();
    } catch (e) {
      fail(String(e));
      setBusy(false);
    }
  }
  return (
    <Sidebar
      collapsible={isMobile ? "offcanvas" : "none"}
      className="sticky top-0 h-svh shrink-0 border-r"
      data-sidebar="sidebar"
    >
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton size="lg" onClick={() => navigate("home")}>
              <ItemMedia
                variant="icon"
                className="rounded-lg border-0 bg-primary text-primary-foreground"
              >
                <CodeXml />
              </ItemMedia>
              <span className="text-lg font-semibold tracking-tight text-foreground">
                Review Desk
              </span>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>
      <ScrollArea
        type="hover"
        scrollHideDelay={500}
        className="min-h-0 flex-1 [&_[data-slot=scroll-area-viewport]>div]:block! [&_[data-slot=scroll-area-scrollbar]]:w-2 [&_[data-slot=scroll-area-thumb]]:bg-sidebar-foreground/25 [&_[data-slot=scroll-area-thumb]]:transition-colors [&_[data-slot=scroll-area-thumb]:hover]:bg-primary/70 [&_[data-slot=scroll-area-thumb]:active]:bg-primary"
      >
        <SidebarContent className="gap-0 overflow-visible">
          {sections.map((group) => (
            <SidebarGroup key={group.name} className="px-3 py-2">
              <SidebarGroupLabel className="mb-1 gap-2 font-semibold text-muted-foreground">
                <group.icon />
                {group.name}
              </SidebarGroupLabel>
              <SidebarGroupContent>
                <SidebarMenu className="gap-0.5">
                  {group.links.map(([key, name, Icon]) => (
                    <SidebarMenuItem key={key}>
                      <SidebarMenuButton
                        isActive={page === key}
                        aria-current={page === key ? "page" : undefined}
                        className="h-8 gap-3 px-3 data-[active=true]:font-semibold"
                        onClick={() => navigate(key)}
                      >
                        <Icon />
                        <span>{name}</span>
                        {key === "tasks" && running > 0 && (
                          <Badge variant="secondary" className="ml-auto">
                            {running}
                          </Badge>
                        )}
                        {key === "guardian-tasks" && guardianRunning > 0 && (
                          <Badge variant="secondary" className="ml-auto">
                            {guardianRunning}
                          </Badge>
                        )}
                        {key === "guardian-approvals" &&
                          guardianPending > 0 && (
                            <Badge variant="destructive" className="ml-auto">
                              {guardianPending}
                            </Badge>
                          )}
                      </SidebarMenuButton>
                    </SidebarMenuItem>
                  ))}
                </SidebarMenu>
              </SidebarGroupContent>
            </SidebarGroup>
          ))}
        </SidebarContent>
      </ScrollArea>
      <SidebarSeparator />
      <SidebarFooter>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton disabled={busy} onClick={() => void exit(false)}>
              <LogOut />
              <span>退出登录</span>
            </SidebarMenuButton>
            {error && <Failure>{error}</Failure>}
          </SidebarMenuItem>
          <SidebarMenuItem>
            <AlertDialog>
              <AlertDialogTrigger asChild>
                <SidebarMenuButton>
                  <Power />
                  <span>退出服务</span>
                </SidebarMenuButton>
              </AlertDialogTrigger>
              <AlertDialogContent>
                <AlertDialogHeader>
                  <AlertDialogTitle>退出本地服务？</AlertDialogTitle>
                  <AlertDialogDescription>
                    正在运行的任务将停止。若只想离开工作台，可直接关闭浏览器标签页。
                  </AlertDialogDescription>
                </AlertDialogHeader>
                {error && <Failure>{error}</Failure>}
                <AlertDialogFooter>
                  <AlertDialogCancel disabled={busy}>取消</AlertDialogCancel>
                  <AlertDialogAction
                    disabled={busy}
                    onClick={(e) => {
                      e.preventDefault();
                      void exit(true);
                    }}
                  >
                    退出服务
                  </AlertDialogAction>
                </AlertDialogFooter>
              </AlertDialogContent>
            </AlertDialog>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarFooter>
    </Sidebar>
  );
}
function ThemeMenu() {
  const [mode, setMode] = useState(
    () => localStorage.getItem("theme") || "system",
  );
  const [dark, setDark] = useState(false);
  useLayoutEffect(() => {
    const match = matchMedia("(prefers-color-scheme: dark)");
    function sync() {
      const enabled = mode === "system" ? match.matches : mode === "dark";
      document.documentElement.classList.toggle("dark", enabled);
      setDark(enabled);
    }
    sync();
    localStorage.setItem("theme", mode);
    match.addEventListener("change", sync);
    return () => match.removeEventListener("change", sync);
  }, [mode]);
  return (
    <div className="flex items-center">
      <Button
        variant="ghost"
        size="icon"
        aria-label={dark ? "切换到浅色模式" : "切换到深色模式"}
        title={dark ? "切换到浅色模式" : "切换到深色模式"}
        onClick={() => setMode(dark ? "light" : "dark")}
      >
        {dark ? <Sun /> : <Moon />}
      </Button>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon" aria-label="切换主题">
            <ChevronDown />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          <DropdownMenuRadioGroup value={mode} onValueChange={setMode}>
            <DropdownMenuRadioItem value="light">
              <Sun />
              浅色
            </DropdownMenuRadioItem>
            <DropdownMenuRadioItem value="dark">
              <Moon />
              深色
            </DropdownMenuRadioItem>
            <DropdownMenuRadioItem value="system">
              <Monitor />
              跟随系统
            </DropdownMenuRadioItem>
          </DropdownMenuRadioGroup>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  );
}
function Dashboard({
  state,
  open,
  select,
  refresh,
}: {
  state: State;
  open: Navigate;
  select: (id: number) => void;
  refresh: Refresh;
}) {
  const metrics = [
    ["项目总数", state.projects.length, FolderGit2, "projects"],
    [
      "扫描任务",
      state.counts.reduce((s, v) => s + v.count, 0),
      Workflow,
      "tasks",
    ],
    [
      "已完成",
      state.counts.find((c) => c.state === "completed")?.count || 0,
      CheckCircle2,
      "tasks",
    ],
    [
      "待处理漏洞",
      state.projects.reduce((s, v) => s + v.unresolved, 0),
      ShieldAlert,
      "findings",
    ],
  ] as const;
  const projects = state.projects.length;
  const online = state.projects.some((p) => p.online);
  const models = state.models.filter((m) => m.ready).length;
  const total = state.counts.reduce((n, c) => n + c.count, 0);
  const ready = Number(projects > 0) + Number(models > 0) + Number(total > 0);
  const recent = state.tasks.slice(0, 5);
  return (
    <>
      <div className="grid grid-cols-2 gap-3 lg:grid-cols-4 md:gap-4">
        {metrics.map(([title, n, Icon, key]) => (
          <Card key={title} className="py-5 shadow-xs">
            <CardHeader className="gap-3 px-4 md:px-5">
              <CardDescription className="text-xs font-medium sm:text-sm">
                {title}
              </CardDescription>
              <CardAction>
                <Button
                  variant="secondary"
                  size="icon-sm"
                  className="bg-primary/10 text-primary hover:bg-primary/15"
                  aria-label={`查看${title}`}
                  onClick={() => open(0, key)}
                >
                  <Icon />
                </Button>
              </CardAction>
              <CardTitle className="text-3xl font-semibold tracking-tight tabular-nums">
                {n}
              </CardTitle>
            </CardHeader>
          </Card>
        ))}
      </div>
      <div className="grid grid-cols-1 gap-5 xl:grid-cols-[minmax(0,1.8fr)_minmax(21rem,1fr)]">
        <Card className="min-w-0 gap-0 shadow-xs">
          <CardHeader className="flex items-center justify-between border-b">
            <CardTitle className="text-base">最近任务</CardTitle>
            <CardAction className="self-center">
              <Button
                variant="ghost"
                size="sm"
                onClick={() => open(0, "tasks")}
              >
                查看全部
                <ArrowRight />
              </Button>
            </CardAction>
          </CardHeader>
          {!recent.length ? (
            <Empty className="min-h-64">
              <EmptyHeader>
                <EmptyMedia
                  variant="icon"
                  className="bg-primary/10 text-primary"
                >
                  <GitPullRequest />
                </EmptyMedia>
                <EmptyTitle>
                  {!projects
                    ? "连接你的第一个项目"
                    : !online
                      ? "等待审查客户端上线"
                      : !models
                        ? "为项目选择模型"
                        : "开始第一次审计"}
                </EmptyTitle>
                <EmptyDescription>
                  {!projects
                    ? "先配对客户端，再选择这台机器上的 Git 仓库或本地文件项目。"
                    : !online
                      ? "上线并绑定已授权的项目后，即可创建任务。"
                      : !models
                        ? "添加兼容 OpenAI 的模型服务，或配置已有模型的密钥。"
                        : "选择项目快照或单次提交，设置预算后开始审查。"}
                </EmptyDescription>
              </EmptyHeader>
              <EmptyContent>
                {!projects ? (
                  <ItemActions>
                    <Button
                      variant="outline"
                      onClick={() => open(0, "clients")}
                    >
                      客户端管理
                    </Button>
                    <NewProject state={state} refresh={refresh} />
                  </ItemActions>
                ) : !online ? (
                  <Button onClick={() => open(0, "projects")}>
                    检查项目绑定
                  </Button>
                ) : !models ? (
                  state.models.length ? (
                    <Button onClick={() => open(0, "models")}>
                      配置模型密钥
                    </Button>
                  ) : (
                    <NewModel refresh={refresh} />
                  )
                ) : (
                  <NewTask state={state} select={select} />
                )}
              </EmptyContent>
            </Empty>
          ) : (
            <CardContent className="pt-2">
              <ItemGroup>
                {recent.map((t) => (
                  <Item key={t.id} className="px-0">
                    <ItemContent className="min-w-0">
                      <ItemTitle className="max-w-full">
                        <Button
                          variant="link"
                          className="h-auto truncate p-0"
                          onClick={() => select(t.id)}
                        >
                          #{t.id}{" "}
                          {
                            state.projects.find((p) => p.id === t.project_id)
                              ?.name
                          }
                        </Button>
                      </ItemTitle>
                      <ItemDescription>
                        {labels[t.kind]} ·{" "}
                        {t.source_type === "local"
                          ? "本地目录"
                          : t.sha.slice(0, 8) || "HEAD"}{" "}
                        · {time(t.created)}
                      </ItemDescription>
                    </ItemContent>
                    <ItemActions>
                      <Status value={t.state} />
                      <Button
                        variant="ghost"
                        size="icon-sm"
                        aria-label={`打开任务 ${t.id}`}
                        onClick={() => select(t.id)}
                      >
                        <ArrowRight />
                      </Button>
                    </ItemActions>
                  </Item>
                ))}
              </ItemGroup>
            </CardContent>
          )}
        </Card>
        <Card className="gap-4 shadow-xs">
          <CardHeader className="gap-4">
            <CardTitle className="text-base">
              {ready === 3 ? "工作区状态" : "快速开始"}
            </CardTitle>
            <CardAction>
              <Badge variant="secondary">{ready} / 3</Badge>
            </CardAction>
            <Progress
              className="col-span-full h-1.5"
              aria-label="配置进度"
              value={(ready * 100) / 3}
            />
          </CardHeader>
          <CardContent>
            <ItemGroup>
              {(
                [
                  [
                    "审查项目",
                    projects ? `已绑定 ${projects} 个项目` : "绑定客户端和源码",
                    projects,
                    "projects",
                  ],
                  [
                    "模型服务",
                    models ? `${models} 个模型已配置` : "设置模型与 API Key",
                    models,
                    "models",
                  ],
                  [
                    "扫描任务",
                    total ? `累计 ${total} 个任务` : "选择范围和预算",
                    total,
                    "tasks",
                  ],
                ] as const
              ).map(([name, desc, count, key], i) => (
                <div key={key}>
                  {i > 0 && <ItemSeparator />}
                  <Item size="sm" className="px-0 py-4">
                    <ItemMedia>
                      {count ? (
                        <CheckCircle2 className="size-5 text-primary" />
                      ) : (
                        <CircleDashed className="size-5 text-muted-foreground" />
                      )}
                    </ItemMedia>
                    <ItemContent>
                      <ItemTitle>{name}</ItemTitle>
                      <ItemDescription className="text-xs">
                        {desc}
                      </ItemDescription>
                    </ItemContent>
                    <ItemActions>
                      <Button
                        variant="ghost"
                        size="icon-sm"
                        aria-label={`进入${name}`}
                        onClick={() => open(0, key)}
                      >
                        <ArrowRight />
                      </Button>
                    </ItemActions>
                  </Item>
                </div>
              ))}
            </ItemGroup>
          </CardContent>
        </Card>
      </div>
    </>
  );
}
function App() {
  const [page, go] = useState("home"),
    [id, task] = useState(0),
    [pid, project] = useState(0),
    [revision, bump] = useState(0),
    [cursors, pageTo] = useState<number[]>([]);
  const refresh = () => bump((n) => n + 1);
  const filter = ["tasks", "forum", "findings"].includes(page);
  const section = sectionFor(page);
  const guardian = guardianViews.find(([key]) => key === page);
  const { running: guardianRunning, pending: guardianPending } =
    useGuardianSummary(revision);
  const { data: state, error } = useData<State>(
    guardian && !id
      ? ""
      : `state?project=${filter ? pid : 0}&before=${filter ? cursors.at(-1) || 0 : 0}`,
    revision,
    5000,
  );
  function open(p: number, view: string) {
    go(view);
    task(0);
    project(
      view === "forum" && !p
        ? state?.tasks.find((t) => t.id === id)?.project_id ||
            pid ||
            state?.projects[0]?.id ||
            0
        : p,
    );
    pageTo([]);
    window.scrollTo(0, 0);
  }
  function select(t: number) {
    task(t);
    refresh();
    window.scrollTo(0, 0);
  }
  const title = section.links.find(([key]) => key === page)?.[1];
  const live = { refresh, revision };
  const p = pid || state?.projects[0]?.id || 0;
  const running = state?.counts.find((c) => c.state === "running")?.count || 0;
  const ready = state?.models.some((m) => m.ready) && state.projects.length > 0;
  return (
    <SidebarProvider open>
      <Navigation
        page={page}
        open={open}
        running={running}
        guardianRunning={guardianRunning}
        guardianPending={guardianPending}
      />
      <SidebarInset
        className={
          id
            ? "min-w-0 bg-background"
            : "min-w-0 bg-muted/50 dark:bg-background"
        }
      >
        <header
          className={
            id
              ? "flex h-12 shrink-0 items-center gap-3 px-4 md:px-6"
              : "flex h-16 shrink-0 items-center gap-3 bg-card px-4 md:px-7 dark:bg-sidebar"
          }
        >
          <SidebarTrigger className="md:hidden" aria-label="打开菜单" />
          <Breadcrumb>
            <BreadcrumbList>
              <BreadcrumbItem className="hidden sm:flex">
                {section.name}
              </BreadcrumbItem>
              <BreadcrumbSeparator className="hidden sm:flex" />
              {id > 0 ? (
                <>
                  <BreadcrumbItem>{title}</BreadcrumbItem>
                  <BreadcrumbSeparator />
                  <BreadcrumbItem>
                    <BreadcrumbPage>任务 #{id}</BreadcrumbPage>
                  </BreadcrumbItem>
                </>
              ) : (
                <BreadcrumbItem>
                  <BreadcrumbPage>{title}</BreadcrumbPage>
                </BreadcrumbItem>
              )}
            </BreadcrumbList>
          </Breadcrumb>
          <div className="ml-auto flex items-center gap-2">
            {!guardian && (
              <Badge
                className="hidden sm:inline-flex"
                variant={error ? "destructive" : "outline"}
              >
                <Activity className={error ? undefined : "text-primary"} />
                {error
                  ? "连接异常"
                  : running
                    ? `${running} 个任务运行中`
                    : "服务就绪"}
              </Badge>
            )}
            {guardian && (
              <Badge
                className="hidden sm:inline-flex"
                variant={
                  guardianPending > 0
                    ? "destructive"
                    : error
                      ? "destructive"
                      : guardianRunning > 0
                        ? "secondary"
                        : "outline"
                }
              >
                {error
                  ? "连接异常"
                  : guardianPending > 0
                    ? `${guardianPending} 项待人工审批`
                    : guardianRunning > 0
                      ? `${guardianRunning} 个内网扫描运行中`
                      : "内网评估就绪"}
              </Badge>
            )}
            <ThemeMenu />
          </div>
        </header>
        <Separator />
        <div
          className={
            id
              ? "flex h-[calc(100dvh-3rem-1px)] min-h-[28rem] w-full min-w-0 flex-col"
              : "grid w-full min-w-0 grid-cols-1 gap-4 p-3 md:gap-5 md:p-5"
          }
        >
          {guardian && !id ? (
            <Guardian
              view={guardian}
              revision={revision}
              refresh={refresh}
              select={select}
            />
          ) : !state ? (
            <Loading error={error} />
          ) : (
            <>
              {error && <Failure>{error}</Failure>}
              {id ? (
                <TaskPage
                  key={id}
                  {...live}
                  state={state}
                  id={id}
                  select={select}
                  guardian={!!guardian}
                  back={() => task(0)}
                />
              ) : (
                <>
                  <div className="flex flex-wrap items-center gap-3">
                    <div className="mr-auto grid gap-1">
                      <h1 className="text-2xl font-semibold tracking-tight">
                        {page === "home" ? "审计概览" : title}
                      </h1>
                      {page === "home" && (
                        <CardDescription>
                          {new Intl.DateTimeFormat("zh-CN", {
                            dateStyle: "full",
                          }).format(new Date())}
                        </CardDescription>
                      )}
                    </div>
                    {filter && state.projects.length > 0 && (
                      <Choice
                        label="选择项目"
                        className="max-w-48"
                        value={String(page === "tasks" ? pid : p)}
                        onValueChange={(v) => open(Number(v), page)}
                        options={[
                          ...((page === "tasks" || page === "findings")
                            ? [["0", "全部项目"] as const]
                            : []),
                          ...state.projects.map(
                            (x) => [String(x.id), x.name] as const,
                          ),
                        ]}
                      />
                    )}
                    {page === "home" &&
                      !ready &&
                      !state.models.length &&
                      !state.projects.length && (
                        <NewModel refresh={refresh} secondary />
                      )}
                    {(page === "tasks" ||
                      (page === "home" && ready && state.tasks.length > 0)) && (
                      <NewTask state={state} select={select} pid={pid} />
                    )}
                  </div>
                  {page === "home" && (
                    <Dashboard
                      state={state}
                      refresh={refresh}
                      open={open}
                      select={select}
                    />
                  )}
                  {page === "sessions" && (
                    <Sessions {...live} select={select} />
                  )}
                  {page === "settings" && (
                    <ContextSettings models={state.models} />
                  )}
                  {page === "clients" && <Clients {...live} />}
                  {page === "projects" && (
                    <Projects state={state} refresh={refresh} open={open} />
                  )}
                  {page === "forum" && (
                    <ProjectForum key={p} {...live} pid={p} />
                  )}
                  {page === "tasks" && (
                    <TaskList
                      key={pid}
                      state={state}
                      select={select}
                      project={pid}
                      refresh={() => {
                        pageTo([]);
                        refresh();
                      }}
                      previous={
                        cursors.length
                          ? () => pageTo(cursors.slice(0, -1))
                          : undefined
                      }
                      next={
                        state.tasks.length >= 50
                          ? () => pageTo([...cursors, state.tasks.at(-1)!.id])
                          : undefined
                      }
                    />
                  )}
                  {page === "findings" && (
                    <Findings {...live} key={p} pid={p} />
                  )}
                  {page === "models" && (
                    <Models state={state} refresh={refresh} />
                  )}
                  {page === "prompts" && <Prompts {...live} />}
                  {page === "python-tools" && <PythonTools {...live} />}
                  {page === "memory" && (
                    <Memory {...live} models={state.models} select={select} />
                  )}
                  {page === "skill" && (
                    <Skills key={page} {...live} select={select} />
                  )}
                </>
              )}
            </>
          )}
        </div>
      </SidebarInset>
    </SidebarProvider>
  );
}
createRoot(document.getElementById("root")!).render(
  <SessionGate theme={<ThemeMenu />}>
    <App />
  </SessionGate>,
);
