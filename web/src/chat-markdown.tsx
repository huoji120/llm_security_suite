import { memo, useEffect, useState } from "react";
import Markdown from "react-markdown";
import remarkGfm from "remark-gfm";
import { Check, Copy } from "lucide-react";
import { Button } from "@/components/ui/button";

export function CopyText({
  text,
  label = "复制",
}: {
  text: string;
  label?: string;
}) {
  const [state, set] = useState<"done" | "failed">();
  useEffect(() => {
    if (!state) return;
    const timer = window.setTimeout(() => set(undefined), 1800);
    return () => clearTimeout(timer);
  }, [state]);
  const title =
    state === "done" ? "已复制" : state === "failed" ? "复制失败" : label;
  return (
    <Button
      type="button"
      size="icon-xs"
      variant="ghost"
      className="shrink-0 text-muted-foreground hover:text-foreground"
      title={title}
      aria-label={title}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text);
          set("done");
        } catch {
          set("failed");
        }
      }}
    >
      {state === "done" ? <Check /> : <Copy />}
    </Button>
  );
}

export function CodeOutput({ title, text }: { title: string; text: string }) {
  return (
    <div className="min-w-0 overflow-hidden bg-muted/65">
      <div className="flex items-center justify-between gap-3 bg-muted/70 px-3 py-1 text-xs text-muted-foreground">
        <span className="truncate">{title}</span>
        <CopyText text={text} label={`复制${title}`} />
      </div>
      <pre className="max-h-80 overflow-auto px-3 py-2.5 font-mono text-[13px] leading-6 break-words whitespace-pre-wrap text-foreground/90">
        {text}
      </pre>
    </div>
  );
}

const plugins = [remarkGfm];
// Omit remote images and raw HTML: model output must not initiate requests.
export const ChatMarkdown = memo(function ChatMarkdown({
  text,
}: {
  text: string;
}) {
  return (
    <div className="chat-markdown min-w-0 wrap-anywhere">
      <Markdown
        remarkPlugins={plugins}
        skipHtml
        components={{
          img: ({ alt }) => <span>{alt}</span>,
          a: ({ href, children }) =>
            href && /^https?:\/\//i.test(href) ? (
              <a
                href={href}
                target="_blank"
                rel="noopener noreferrer"
                className="text-primary underline underline-offset-4"
              >
                {children}
              </a>
            ) : (
              <span>{children}</span>
            ),
          pre: ({ node, children }) => {
            const code = node?.children[0];
            if (code?.type !== "element") return <pre>{children}</pre>;
            const body = code.children[0];
            if (body?.type !== "text") return <pre>{children}</pre>;
            const lang = String(code.properties.className || "").replace(
              /^language-/,
              "",
            );
            return (
              <CodeOutput
                title={lang || "代码"}
                text={body.value.replace(/\n$/, "")}
              />
            );
          },
          table: ({ children }) => (
            <div className="overflow-x-auto">
              <table>{children}</table>
            </div>
          ),
          input: ({ checked }) => <span>{checked ? "[x] " : "[ ] "}</span>,
        }}
      >
        {text}
      </Markdown>
    </div>
  );
});
