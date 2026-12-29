import { useRouteError } from "react-router";
import { BinLogo, Button } from "./ui";

/** Shown instead of an empty page when drawing the panel fails. */
export function CrashPage() {
  const error = useRouteError();
  return (
    <div className="flex min-h-dvh flex-col items-center justify-center gap-4 p-6 text-center">
      <BinLogo className="h-9 w-auto" />
      <h1 className="text-lg font-semibold text-ink">This page could not be shown</h1>
      <p className="max-w-md text-sm text-muted">Your files are safe: only the panel failed. Go back to your buckets, or reload the page.</p>
      <code className="max-w-md rounded-md bg-sunken p-3 text-xs break-words text-muted">{error instanceof Error ? error.message : String(error)}</code>
      <div className="flex gap-3">
        <Button onClick={() => location.reload()}>Reload</Button>
        {/* A full load, not a router link: it starts clean. */}
        <Button variant="primary" onClick={() => location.assign("/buckets")}>
          Go to buckets
        </Button>
      </div>
    </div>
  );
}
