/**
 * Where to go after signing in: a page of this panel, or "/buckets" when
 * `next` (which comes from the link) is anything else. The router refuses to
 * leave the site by throwing, which would show an empty page.
 */
export function localPath(next: string | null): string {
  const home = "/buckets";
  // Browsers drop tabs and line breaks from a URL and read "\" as "/".
  if (!next || !next.startsWith("/") || /[\u0000-\u001f\u007f\\]/.test(next)) return home;
  const base = "http://panel.invalid";
  try {
    const url = new URL(next, base);
    // "." and ".." are resolved by now: "/x/..//site" is "//site".
    if (url.origin !== base || url.pathname.startsWith("//")) return home;
    return url.pathname + url.search + url.hash;
  } catch {
    return home;
  }
}
