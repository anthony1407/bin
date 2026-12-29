import { useEffect, useMemo, useState } from "react";
import { categories } from "../../lib/fileKinds";
import { api, type Bucket, type BucketBreakdown } from "../../api";
import { bytes, count, relative } from "../../lib/format";
import { Button, errorText, Modal, Spinner } from "../../components/ui";

const DONUT_COLORS = ["#3b82f6","#a855f7","#10b981","#f59e0b","#ec4899","#64748b"];

function DonutChart({ data, size = 160 }: { data: { label: string; value: number; color: string }[]; size?: number }) {
  const total = data.reduce((a, b) => a + b.value, 0) || 1;
  const r = size / 2 - 12;
  const c = 2 * Math.PI * r;
  let offset = 0;
  return (
    <svg width={size} height={size} viewBox={`0 0 ${size} ${size}`} className="mx-auto">
      <circle cx={size/2} cy={size/2} r={r} fill="none" stroke="var(--sunken)" strokeWidth={20} />
      {data.map((d) => {
        const pct = d.value / total;
        if (pct < 0.005) { offset += pct * c; return null; }
        const dash = pct * c;
        const el = (
          <circle
            key={d.label}
            cx={size/2} cy={size/2} r={r}
            fill="none"
            stroke={d.color}
            strokeWidth={20}
            strokeDasharray={`${dash} ${c - dash}`}
            strokeDashoffset={-offset}
            strokeLinecap="butt"
            transform={`rotate(-90 ${size/2} ${size/2})`}
            className="transition-all duration-500"
          >
            <title>{d.label}: {Math.round(pct * 100)}%</title>
          </circle>
        );
        offset += dash;
        return el;
      })}
      <text x={size/2} y={size/2 - 6} textAnchor="middle" className="fill-ink text-lg font-bold" fontSize="18">{data.reduce((a,b) => a + (b.value > 0 ? 1 : 0), 0)}</text>
      <text x={size/2} y={size/2 + 12} textAnchor="middle" className="fill-muted text-[10px]" fontSize="10">categories</text>
    </svg>
  );
}

export function BucketAnalyticsModal({ open, onClose, bucket, meta }: { open: boolean; onClose: () => void; bucket: string; meta: Bucket | null }) {
  const [data, setData] = useState<BucketBreakdown | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    if (!open) return;
    let current = true;
    setData(null);
    setError("");
    api
      .breakdown(bucket)
      .then((d) => current && setData(d))
      .catch((e) => current && setError(errorText(e)));
    return () => {
      current = false;
    };
  }, [open, bucket]);
  return (
    <Modal open={open} onClose={onClose} title={`Storage Analytics: s3://${bucket}`} footer={<Button onClick={onClose}>Close</Button>}>
      {data ? (
        <BucketAnalytics data={data} meta={meta} />
      ) : error ? (
        <p className="py-6 text-center text-sm text-danger">{error}</p>
      ) : (
        <div className="flex justify-center py-10">
          <Spinner />
        </div>
      )}
    </Modal>
  );
}

function BucketAnalytics({ data, meta }: { data: BucketBreakdown; meta: Bucket | null }) {
  const breakdown = categories(data.extensions).map((c, i) => ({ ...c, color: DONUT_COLORS[i] }));
  const totalBytes = data.size || 1;
  const avgSize = data.objects > 0 ? Math.round(data.size / data.objects) : 0;
  // The bucket's totals also count older versions, which are not read here.
  const versioned = !!meta?.versioning;

  // Growth projection: as if the bucket had filled evenly since its oldest file.
  const growthEstimate = useMemo(() => {
    if (data.objects < 2 || !data.oldest) return null;
    const daysActive = Math.max((Date.now() - new Date(data.oldest).getTime()) / 86400000, 1);
    const perDay = data.size / daysActive;
    return { perDay, in30d: data.size + perDay * 30, in90d: data.size + perDay * 90 };
  }, [data]);

  const donutData = breakdown.map((c) => ({ label: c.label, value: c.size, color: c.color }));

  return (
      <div className="space-y-6">
        {/* Metric stats */}
        <div className="grid grid-cols-3 gap-3">
          <div className="rounded-lg border border-line bg-sunken/40 p-3 text-center">
            <span className="label-strip text-[10px] block">total stored</span>
            <span className="font-mono text-base font-bold text-ink">
              {bytes(versioned ? meta.size : data.size)}
            </span>
          </div>
          <div className="rounded-lg border border-line bg-sunken/40 p-3 text-center">
            <span className="label-strip text-[10px] block">total objects</span>
            <span className="font-mono text-base font-bold text-ink">
              {count(versioned ? meta.objects : data.objects)}
            </span>
          </div>
          <div className="rounded-lg border border-line bg-sunken/40 p-3 text-center">
            <span className="label-strip text-[10px] block">avg file size</span>
            <span className="font-mono text-base font-bold text-ink">
              {bytes(avgSize)}
            </span>
          </div>
        </div>

        {versioned && (
          <p className="text-xs text-muted">The totals above include older versions of the files. Everything below counts only the current ones, those in the trash too.</p>
        )}

        {/* Donut chart + Legend */}
        <div className="flex flex-col sm:flex-row items-center gap-4">
          <DonutChart data={donutData} />
          <div className="flex-1 space-y-1.5">
            <span className="label-strip text-[10px] block">type breakdown</span>
            {breakdown.map((cat) => {
              const pct = Math.round((cat.size / totalBytes) * 100);
              return (
                <div key={cat.label} className="flex items-center gap-2 text-xs">
                  <span className="size-2.5 rounded-full shrink-0" style={{ backgroundColor: cat.color }} />
                  <span className="truncate text-muted">{cat.label}</span>
                  <span className="font-mono text-[10px] text-muted ml-auto">{count(cat.objects)} files</span>
                  <span className="font-mono font-semibold text-ink w-9 text-right">{pct}%</span>
                </div>
              );
            })}
          </div>
        </div>

        {/* Breakdown bar */}
        <div className="space-y-2">
          <div className="flex items-center justify-between text-xs font-semibold text-ink">
            <span>Storage Distribution</span>
            <span className="text-muted font-normal text-[11px] font-mono">{count(data.objects)} files analyzed</span>
          </div>
          <div className="flex h-3 w-full overflow-hidden rounded-full bg-sunken">
            {breakdown.map((cat) => {
              const pct = (cat.size / totalBytes) * 100;
              if (pct < 0.5) return null;
              return (
                <div
                  key={cat.label}
                  className="h-full transition-all"
                  style={{ width: `${pct}%`, backgroundColor: cat.color }}
                  title={`${cat.label}: ${bytes(cat.size)} (${Math.round(pct)}%)`}
                />
              );
            })}
          </div>
        </div>

        {/* Growth projection */}
        {growthEstimate && (
          <div className="space-y-2">
            <span className="label-strip text-[10px] block">growth projection (estimated)</span>
            <div className="grid grid-cols-3 gap-3">
              <div className="rounded-lg border border-line bg-sunken/40 p-2.5 text-center">
                <span className="text-[10px] text-muted block">~per day</span>
                <span className="font-mono text-xs font-bold text-ink">{bytes(growthEstimate.perDay)}</span>
              </div>
              <div className="rounded-lg border border-line bg-sunken/40 p-2.5 text-center">
                <span className="text-[10px] text-muted block">est. 30 days</span>
                <span className="font-mono text-xs font-bold text-ink">{bytes(growthEstimate.in30d)}</span>
              </div>
              <div className="rounded-lg border border-line bg-sunken/40 p-2.5 text-center">
                <span className="text-[10px] text-muted block">est. 90 days</span>
                <span className="font-mono text-xs font-bold text-ink">{bytes(growthEstimate.in90d)}</span>
              </div>
            </div>
          </div>
        )}

        {/* Top 10 largest files */}
        <div className="space-y-2">
          <span className="label-strip text-[10px] block">Top 10 Largest Objects</span>
          <div className="divide-y divide-line rounded-lg border border-line text-xs font-mono max-h-52 overflow-y-auto">
            {data.largest.map((o, idx) => (
              <div key={o.key} className="flex items-center justify-between p-2.5 hover:bg-sunken/40">
                <div className="flex items-center gap-2 truncate pr-4">
                  <span className="text-muted text-[10px] w-4 shrink-0 font-bold">#{idx + 1}</span>
                  <span className="truncate text-ink">{o.key}</span>
                </div>
                <div className="flex items-center gap-3 shrink-0 text-muted">
                  <span className="text-ink font-semibold">{bytes(o.size)}</span>
                  <span className="text-[10px] hidden sm:inline">{relative(o.lastModified)}</span>
                </div>
              </div>
            ))}
            {data.largest.length === 0 && (
              <div className="p-4 text-center text-muted italic">No objects in this bucket yet</div>
            )}
          </div>
        </div>
      </div>
  );
}
