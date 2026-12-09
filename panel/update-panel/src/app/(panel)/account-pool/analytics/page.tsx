"use client";

import { useCallback, useEffect, useState } from "react";
import {
  getAccountPoolAnalytics,
  getAccountPoolOptions,
  type AccountPoolEvent,
} from "@/lib/api/client";

type PoolWebsite = { id: number; name: string; domain: string };
type ResellerOpt = { id: number; username: string };

export default function AccountPoolAnalyticsPage() {
  const [counts, setCounts] = useState<Record<string, number>>({});
  const [events, setEvents] = useState<AccountPoolEvent[]>([]);
  const [websites, setWebsites] = useState<PoolWebsite[]>([]);
  const [resellers, setResellers] = useState<ResellerOpt[]>([]);
  const [isMaster, setIsMaster] = useState(false);

  const [filterWebsite, setFilterWebsite] = useState<string>("all");
  const [filterReseller, setFilterReseller] = useState<string>("all");
  const [page, setPage] = useState(1);
  const [total, setTotal] = useState(0);
  const pageSize = 25;
  const [loading, setLoading] = useState(false);

  useEffect(() => {
    getAccountPoolOptions()
      .then((res) => {
        setWebsites(res.websites || []);
        setResellers(res.resellers || []);
        setIsMaster(!!res.is_master);
      })
      .catch(() => {});
  }, []);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const res = await getAccountPoolAnalytics({
        website_id: filterWebsite !== "all" ? filterWebsite : undefined,
        reseller_id: filterReseller !== "all" ? filterReseller : undefined,
        page,
        page_size: pageSize,
      });
      setCounts(res.counts || {});
      setEvents(res.events || []);
      setTotal(res.total || 0);
    } finally {
      setLoading(false);
    }
  }, [filterWebsite, filterReseller, page]);

  useEffect(() => {
    load();
  }, [load]);

  const totalPages = Math.max(1, Math.ceil(total / pageSize));

  return (
    <div data-page className="space-y-6 p-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold">Auto-Pool Analytics &amp; Logs</h1>
          <p className="text-sm text-muted-foreground">
            Dedicated failover, activation, and manual switch history for Auto-Pool tools.
          </p>
        </div>
        <div className="flex flex-wrap gap-2">
          <select
            value={filterWebsite}
            onChange={(e) => {
              setFilterWebsite(e.target.value);
              setPage(1);
            }}
            className="rounded border border-border bg-background px-2.5 py-1.5 text-sm"
          >
            <option value="all">All Auto-Pool Websites</option>
            {websites.map((w) => (
              <option key={w.id} value={String(w.id)}>
                {w.name} ({w.domain})
              </option>
            ))}
          </select>

          {isMaster && (
            <select
              value={filterReseller}
              onChange={(e) => {
                setFilterReseller(e.target.value);
                setPage(1);
              }}
              className="rounded border border-border bg-background px-2.5 py-1.5 text-sm"
            >
              <option value="all">All Resellers</option>
              {resellers.map((r) => (
                <option key={r.id} value={String(r.id)}>
                  {r.username}
                </option>
              ))}
            </select>
          )}
        </div>
      </div>

      <div className="grid grid-cols-2 gap-3 sm:grid-cols-5">
        {[
          { k: "total", label: "Total Accounts" },
          { k: "active", label: "Active" },
          { k: "standby", label: "Standby" },
          { k: "disabled", label: "Disabled" },
          { k: "bad_creds", label: "Bad Creds" },
        ].map((c) => (
          <div key={c.k} className="rounded-lg border border-border bg-card p-3">
            <div className="text-xs text-muted-foreground">{c.label}</div>
            <div className="mt-1 text-2xl font-semibold">{counts[c.k] ?? 0}</div>
          </div>
        ))}
      </div>

      <div className="overflow-x-auto rounded-lg border border-border bg-card">
        <table className="w-full text-left text-sm">
          <thead className="border-b border-border bg-muted/40 text-xs uppercase text-muted-foreground">
            <tr>
              <th className="px-3 py-2">Time</th>
              <th className="px-3 py-2">Website</th>
              <th className="px-3 py-2">Event</th>
              <th className="px-3 py-2">From</th>
              <th className="px-3 py-2">To</th>
              <th className="px-3 py-2">Reason</th>
            </tr>
          </thead>
          <tbody>
            {loading && events.length === 0 ? (
              <tr>
                <td colSpan={6} className="px-3 py-6 text-center text-muted-foreground">
                  Loading...
                </td>
              </tr>
            ) : events.length === 0 ? (
              <tr>
                <td colSpan={6} className="px-3 py-6 text-center text-muted-foreground">
                  No failover or switch events yet.
                </td>
              </tr>
            ) : (
              events.map((ev) => (
                <tr key={ev.id} className="border-b border-border/60">
                  <td className="px-3 py-2 font-mono text-xs text-muted-foreground">
                    {ev.created_at}
                  </td>
                  <td className="px-3 py-2 text-xs">
                    {ev.website_domain || ev.website_name || `#${ev.website_id}`}
                  </td>
                  <td className="px-3 py-2 text-xs font-medium">{ev.event_type}</td>
                  <td className="px-3 py-2 font-mono text-xs">{ev.from_email || "—"}</td>
                  <td className="px-3 py-2 font-mono text-xs">{ev.to_email || "—"}</td>
                  <td className="px-3 py-2 text-xs text-muted-foreground">{ev.reason || "—"}</td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>

      {/* Pagination */}
      <div className="flex items-center justify-between text-xs text-muted-foreground">
        <span>
          Showing {events.length} of {total} events (Page {page} of {totalPages})
        </span>
        <div className="flex gap-2">
          <button
            type="button"
            disabled={page <= 1}
            onClick={() => setPage((p) => Math.max(1, p - 1))}
            className="rounded border border-border px-2.5 py-1 hover:bg-muted disabled:opacity-40"
          >
            Previous
          </button>
          <button
            type="button"
            disabled={page >= totalPages}
            onClick={() => setPage((p) => Math.min(totalPages, p + 1))}
            className="rounded border border-border px-2.5 py-1 hover:bg-muted disabled:opacity-40"
          >
            Next
          </button>
        </div>
      </div>
    </div>
  );
}
