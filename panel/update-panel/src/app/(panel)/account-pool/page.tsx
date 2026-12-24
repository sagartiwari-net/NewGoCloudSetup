"use client";

import Link from "next/link";
import { useCallback, useEffect, useMemo, useState } from "react";
import {
  bulkAddAccountPool,
  deleteAccountPool,
  getAccountPoolOptions,
  listAccountPool,
  saveAccountPool,
  setAccountPoolProxy,
  switchAccountPool,
  testAccountPool,
  type AccountPoolItem,
  type PoolProxyChoice,
} from "@/lib/api/client";

type PoolWebsite = {
  id: number;
  name: string;
  domain: string;
  tool_name: string;
  proxies: PoolProxyChoice[];
};
type ResellerOpt = { id: number; username: string };

const STATUS_BADGE: Record<string, string> = {
  active: "bg-emerald-500/15 text-emerald-600 border-emerald-500/30",
  standby: "bg-sky-500/15 text-sky-600 border-sky-500/30",
  disabled: "bg-rose-500/15 text-rose-600 border-rose-500/30",
  bad_creds: "bg-amber-500/15 text-amber-600 border-amber-500/30",
  cooldown: "bg-orange-500/15 text-orange-600 border-orange-500/30",
};

function SearchableWebsitePicker({
  websites,
  value,
  onChange,
  allowAll,
  placeholder,
}: {
  websites: PoolWebsite[];
  value: string;
  onChange: (val: string) => void;
  allowAll?: boolean;
  placeholder?: string;
}) {
  const [open, setOpen] = useState(false);
  const [q, setQ] = useState("");

  const filtered = useMemo(() => {
    const low = q.trim().toLowerCase();
    if (!low) return websites;
    return websites.filter(
      (w) =>
        w.name.toLowerCase().includes(low) ||
        w.domain.toLowerCase().includes(low)
    );
  }, [websites, q]);

  const selectedLabel = useMemo(() => {
    if (allowAll && value === "all") return "All Websites";
    const found = websites.find((w) => String(w.id) === value);
    return found ? `${found.name} (${found.domain})` : placeholder || "Select Website...";
  }, [websites, value, allowAll, placeholder]);

  return (
    <div className="relative">
      <button
        type="button"
        onClick={() => setOpen((v) => !v)}
        className="flex w-full items-center justify-between rounded border border-border bg-background px-2.5 py-1.5 text-left text-sm hover:bg-muted/40"
      >
        <span className="truncate">{selectedLabel}</span>
        <span className="ml-2 text-xs text-muted-foreground">▾</span>
      </button>
      {open && (
        <div className="absolute left-0 right-0 z-30 mt-1 rounded-md border border-border bg-popover p-1.5 shadow-lg">
          <input
            value={q}
            onChange={(e) => setQ(e.target.value)}
            placeholder="Search website..."
            autoFocus
            className="mb-1.5 w-full rounded border border-border bg-background px-2 py-1 text-xs"
          />
          <div className="max-h-52 overflow-y-auto">
            {allowAll && (
              <button
                type="button"
                onClick={() => {
                  onChange("all");
                  setOpen(false);
                  setQ("");
                }}
                className={`block w-full rounded px-2 py-1.5 text-left text-xs hover:bg-muted ${
                  value === "all" ? "bg-muted font-medium" : ""
                }`}
              >
                All Websites
              </button>
            )}
            {filtered.length === 0 ? (
              <div className="px-2 py-2 text-xs text-muted-foreground">No websites found</div>
            ) : (
              filtered.map((w) => (
                <button
                  key={w.id}
                  type="button"
                  onClick={() => {
                    onChange(String(w.id));
                    setOpen(false);
                    setQ("");
                  }}
                  className={`block w-full rounded px-2 py-1.5 text-left text-xs hover:bg-muted ${
                    String(w.id) === value ? "bg-muted font-medium" : ""
                  }`}
                >
                  {w.name} <span className="text-muted-foreground">({w.domain})</span>
                </button>
              ))
            )}
          </div>
        </div>
      )}
    </div>
  );
}

export default function AccountPoolPage() {
  const [tab, setTab] = useState<"live" | "failed">("live");
  const [items, setItems] = useState<AccountPoolItem[]>([]);
  const [counts, setCounts] = useState<Record<string, number>>({});
  const [websites, setWebsites] = useState<PoolWebsite[]>([]);
  const [resellers, setResellers] = useState<ResellerOpt[]>([]);
  const [isMaster, setIsMaster] = useState(false);

  const [filterWebsite, setFilterWebsite] = useState<string>("all");
  const [filterReseller, setFilterReseller] = useState<string>("all");
  const [search, setSearch] = useState("");
  const [page, setPage] = useState(1);
  const [total, setTotal] = useState(0);
  const pageSize = 25;

  const [loading, setLoading] = useState(false);
  const [toast, setToast] = useState<string>("");

  // Add form (tool auto-detected from website!)
  const [websiteId, setWebsiteId] = useState<string>("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [proxyId, setProxyId] = useState(0);
  const [proxyBusyId, setProxyBusyId] = useState<number | null>(null);
  const [notes, setNotes] = useState("");
  const [bulkMode, setBulkMode] = useState(false);
  const [bulkLines, setBulkLines] = useState("");
  const [busyId, setBusyId] = useState<number | null>(null);
  const [switching, setSwitching] = useState(false);

  const showToast = (msg: string) => {
    setToast(msg);
    setTimeout(() => setToast((cur) => (cur === msg ? "" : cur)), 3500);
  };

  useEffect(() => {
    getAccountPoolOptions()
      .then((res) => {
        setWebsites(res.websites || []);
        setResellers(res.resellers || []);
        setIsMaster(!!res.is_master);
        if (res.websites && res.websites.length > 0 && !websiteId) {
          setWebsiteId(String(res.websites[0].id));
        }
      })
      .catch(() => {});
  }, []);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const data = await listAccountPool({
        website_id: filterWebsite !== "all" ? filterWebsite : undefined,
        reseller_id: filterReseller !== "all" ? filterReseller : undefined,
        tab,
        q: search.trim() || undefined,
        page,
        page_size: pageSize,
      });
      setItems(data.items || []);
      setCounts(data.counts || {});
      setTotal(data.total || 0);
    } catch (e: any) {
      showToast(`Error: ${e.message}`);
    } finally {
      setLoading(false);
    }
  }, [filterWebsite, filterReseller, tab, search, page]);

  useEffect(() => {
    load();
  }, [load]);

  const rowProxies = (row: AccountPoolItem) =>
    websites.find((w) => w.id === row.website_id)?.proxies ?? [];
  const formProxies = websites.find((w) => String(w.id) === websiteId)?.proxies ?? [];

  // Proxies differ per website, so a new website starts without one.
  const chooseWebsite = (val: string) => {
    if (val !== websiteId) setProxyId(0);
    setWebsiteId(val);
  };

  const handleProxyChange = async (row: AccountPoolItem, next: number) => {
    setProxyBusyId(row.id);
    try {
      await setAccountPoolProxy(row.id, next);
      showToast(next ? "Proxy saved. Press Test Login to check it" : "Proxy removed");
      await load();
    } catch (err: any) {
      showToast(`Error: ${err.message}`);
    } finally {
      setProxyBusyId(null);
    }
  };

  const totalPages = Math.max(1, Math.ceil(total / pageSize));

  const copyText = async (val: string, label: string) => {
    try {
      await navigator.clipboard.writeText(val);
      showToast(`Copied ${label}`);
    } catch {
      showToast("Copy failed");
    }
  };

  const handleAddSingle = async (e: React.FormEvent) => {
    e.preventDefault();
    const wid = Number(websiteId);
    if (!wid) {
      showToast("Please select a Website");
      return;
    }
    try {
      await saveAccountPool({
        website_id: wid,
        email: email.trim(),
        password,
        proxy_id: proxyId,
        notes: notes.trim(),
      });
      setEmail("");
      setPassword("");
      setNotes("");
      showToast("Account added to pool");
      load();
    } catch (err: any) {
      showToast(`Error: ${err.message}`);
    }
  };

  const handleBulkAdd = async (e: React.FormEvent) => {
    e.preventDefault();
    const wid = Number(websiteId);
    if (!wid) {
      showToast("Please select a Website");
      return;
    }
    try {
      const res = await bulkAddAccountPool({
        website_id: wid,
        proxy_id: proxyId,
        lines: bulkLines,
      });
      setBulkLines("");
      showToast(`Added ${res.added} accounts (skipped ${res.skipped})`);
      load();
    } catch (err: any) {
      showToast(`Error: ${err.message}`);
    }
  };

  const handleTest = async (id: number) => {
    setBusyId(id);
    try {
      const res = await testAccountPool(id);
      if (res.ok && res.proxy_failed) {
        showToast("Login OK, but not through the chosen proxy: it did not work. Choose another one");
      } else if (res.ok) {
        showToast(`Login OK! user_id=${res.user_id}, cookie=${res.cookie_len}B`);
      } else {
        showToast(`Failed (${res.status}): ${res.message_code || res.message}`);
      }
      load();
    } catch (err: any) {
      showToast(`Test error: ${err.message}`);
    } finally {
      setBusyId(null);
    }
  };

  const handleSwitch = async () => {
    const wid = Number(filterWebsite !== "all" ? filterWebsite : websiteId);
    if (!wid) {
      showToast("Select a Website first to switch");
      return;
    }
    setSwitching(true);
    try {
      const res = await switchAccountPool({
        website_id: wid,
        tool_name: "semrush",
        mark_status: "standby",
        reason: "manual_switch",
      });
      if (res.ok && res.account) {
        showToast(`Switched active account to ${res.account.email}`);
      } else {
        showToast(`Switch failed: ${res.error}`);
      }
      load();
    } catch (err: any) {
      showToast(`Switch error: ${err.message}`);
    } finally {
      setSwitching(false);
    }
  };

  const handleDelete = async (id: number) => {
    if (!confirm("Delete this account from pool?")) return;
    try {
      await deleteAccountPool(id);
      showToast("Deleted");
      load();
    } catch (err: any) {
      showToast(`Error: ${err.message}`);
    }
  };

  return (
    <div data-page className="space-y-6 p-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-semibold">Auto-Pool Accounts</h1>
          <p className="text-sm text-muted-foreground">
            Website-isolated auto-failover pool. Blocked/failed accounts move to the Failed tab and auto-delete after 48 hours.
          </p>
        </div>
        {toast && (
          <div className="rounded-md border border-emerald-500/40 bg-emerald-500/10 px-3 py-1.5 text-sm text-emerald-700 dark:text-emerald-300">
            {toast}
          </div>
        )}
      </div>

      {/* Summary cards */}
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-5">
        {[
          { k: "total", label: "Total" },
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

      {/* Add / Bulk Add — tool auto-detected from selected website */}
      <div className="rounded-lg border border-border bg-card p-4">
        <div className="mb-3 flex items-center justify-between">
          <h2 className="text-sm font-semibold">
            {bulkMode ? "Bulk Add Accounts" : "Add Account"}
          </h2>
          <button
            type="button"
            onClick={() => setBulkMode((v) => !v)}
            className="rounded border border-border px-2.5 py-1 text-xs hover:bg-muted"
          >
            {bulkMode ? "Switch to Single Add" : "Switch to Bulk Add"}
          </button>
        </div>

        <form
          onSubmit={bulkMode ? handleBulkAdd : handleAddSingle}
          className="grid grid-cols-1 gap-3 md:grid-cols-6"
        >
          <div className="md:col-span-3">
            <SearchableWebsitePicker
              websites={websites}
              value={websiteId}
              onChange={chooseWebsite}
              placeholder="Select Auto-Pool Website..."
            />
          </div>

          <div className="md:col-span-3">
            <select
              aria-label="Proxy"
              value={String(proxyId)}
              onChange={(e) => setProxyId(Number(e.target.value))}
              className="w-full rounded border border-border bg-background px-2.5 py-1.5 text-sm"
            >
              <option value="0">No proxy</option>
              {formProxies.map((p) => (
                <option key={p.id} value={String(p.id)}>
                  {p.label}
                </option>
              ))}
            </select>
            {websiteId && formProxies.length === 0 && (
              <p className="mt-1 text-xs text-muted-foreground">
                This website has no active proxy yet.{" "}
                <Link href="/proxies" className="underline">
                  Add one in Proxy Manager
                </Link>
              </p>
            )}
          </div>

          {bulkMode ? (
            <textarea
              value={bulkLines}
              onChange={(e) => setBulkLines(e.target.value)}
              placeholder={"email1@example.com:password1\nemail2@example.com:password2"}
              rows={4}
              className="rounded border border-border bg-background p-2.5 font-mono text-xs md:col-span-5"
              required
            />
          ) : (
            <>
              <input
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                placeholder="Email"
                className="rounded border border-border bg-background px-2.5 py-1.5 text-sm md:col-span-2"
                required
              />
              <input
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder="Password"
                className="rounded border border-border bg-background px-2.5 py-1.5 text-sm md:col-span-2"
                required
              />
              <input
                value={notes}
                onChange={(e) => setNotes(e.target.value)}
                placeholder="Notes (optional)"
                className="rounded border border-border bg-background px-2.5 py-1.5 text-sm"
              />
            </>
          )}

          <button
            type="submit"
            className="rounded bg-primary px-4 py-1.5 text-sm font-medium text-primary-foreground hover:opacity-90"
          >
            {bulkMode ? "Bulk Add" : "Add"}
          </button>
        </form>
      </div>

      {/* Tabs + Clean Single-Row Filters */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="inline-flex rounded-lg border border-border bg-muted/40 p-1">
          <button
            type="button"
            onClick={() => {
              setTab("live");
              setPage(1);
            }}
            className={`rounded-md px-3 py-1 text-sm font-medium transition ${
              tab === "live"
                ? "bg-background text-foreground shadow-sm"
                : "text-muted-foreground hover:text-foreground"
            }`}
          >
            Active &amp; Standby ({counts.live_tab ?? 0})
          </button>
          <button
            type="button"
            onClick={() => {
              setTab("failed");
              setPage(1);
            }}
            className={`rounded-md px-3 py-1 text-sm font-medium transition ${
              tab === "failed"
                ? "bg-background text-foreground shadow-sm"
                : "text-muted-foreground hover:text-foreground"
            }`}
          >
            Blocked / Failed ({counts.failed_tab ?? 0})
          </button>
        </div>

        <button
          type="button"
          onClick={handleSwitch}
          disabled={switching}
          className="rounded border border-emerald-500/40 bg-emerald-500/15 px-3 py-1.5 text-sm font-medium text-emerald-700 hover:bg-emerald-500/25 disabled:opacity-50 dark:text-emerald-300"
        >
          {switching ? "Switching..." : "Switch Active Now"}
        </button>
      </div>

      <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
        <SearchableWebsitePicker
          websites={websites}
          value={filterWebsite}
          onChange={(v) => {
            setFilterWebsite(v);
            setPage(1);
          }}
          allowAll
        />

        {isMaster ? (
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
        ) : (
          <div />
        )}

        <input
          value={search}
          onChange={(e) => {
            setSearch(e.target.value);
            setPage(1);
          }}
          placeholder="Search email or notes..."
          className="rounded border border-border bg-background px-2.5 py-1.5 text-sm"
        />
      </div>

      {/* Table */}
      <div className="overflow-x-auto rounded-lg border border-border bg-card">
        <table className="w-full text-left text-sm">
          <thead className="border-b border-border bg-muted/40 text-xs uppercase text-muted-foreground">
            <tr>
              <th className="px-3 py-2">Website</th>
              <th className="px-3 py-2">Email</th>
              <th className="px-3 py-2">Password</th>
              <th className="px-3 py-2">Proxy</th>
              <th className="px-3 py-2">Status</th>
              <th className="px-3 py-2">Last Error</th>
              <th className="px-3 py-2 text-right">Actions</th>
            </tr>
          </thead>
          <tbody>
            {loading && items.length === 0 ? (
              <tr>
                <td colSpan={7} className="px-3 py-6 text-center text-muted-foreground">
                  Loading...
                </td>
              </tr>
            ) : items.length === 0 ? (
              <tr>
                <td colSpan={7} className="px-3 py-6 text-center text-muted-foreground">
                  {tab === "live"
                    ? "No active or standby accounts."
                    : "No blocked or failed accounts."}
                </td>
              </tr>
            ) : (
              items.map((row) => (
                <tr key={row.id} className="border-b border-border/60">
                  <td className="px-3 py-2 text-xs text-muted-foreground">
                    {row.website_domain || row.website_name || `#${row.website_id}`}
                  </td>
                  <td className="px-3 py-2 font-mono text-xs">
                    <div className="flex items-center gap-1.5">
                      <span>{row.email}</span>
                      <button
                        type="button"
                        onClick={() => copyText(row.email, "email")}
                        className="rounded border border-border px-1.5 py-0.5 text-[10px] hover:bg-muted"
                      >
                        Copy
                      </button>
                    </div>
                  </td>
                  <td className="px-3 py-2 font-mono text-xs">
                    <div className="flex items-center gap-1.5">
                      <span>••••••••</span>
                      <button
                        type="button"
                        onClick={() => copyText(row.password, "password")}
                        className="rounded border border-border px-1.5 py-0.5 text-[10px] hover:bg-muted"
                      >
                        Copy
                      </button>
                    </div>
                  </td>
                  <td className="px-3 py-2">
                    <select
                      aria-label={`Proxy for ${row.email}`}
                      value={String(row.proxy_id)}
                      disabled={proxyBusyId === row.id}
                      onChange={(e) => handleProxyChange(row, Number(e.target.value))}
                      className="w-44 rounded border border-border bg-background px-2 py-1 text-xs disabled:opacity-50"
                    >
                      <option value="0">No proxy</option>
                      {row.proxy_id !== 0 && !rowProxies(row).some((p) => p.id === row.proxy_id) && (
                        <option value={String(row.proxy_id)} disabled>
                          {row.proxy_label}
                        </option>
                      )}
                      {rowProxies(row).map((p) => (
                        <option key={p.id} value={String(p.id)}>
                          {p.label}
                        </option>
                      ))}
                    </select>
                  </td>
                  <td className="px-3 py-2">
                    <span
                      className={`inline-block rounded border px-2 py-0.5 text-xs font-medium ${
                        STATUS_BADGE[row.status] || "border-border"
                      }`}
                    >
                      {row.status}
                    </span>
                  </td>
                  <td className="max-w-[240px] truncate px-3 py-2 text-xs text-rose-500">
                    {row.last_error || "—"}
                  </td>
                  <td className="px-3 py-2 text-right">
                    <div className="flex justify-end gap-1.5">
                      <button
                        type="button"
                        disabled={busyId === row.id}
                        onClick={() => handleTest(row.id)}
                        className="whitespace-nowrap rounded border border-sky-500/40 bg-sky-500/10 px-2 py-1 text-xs text-sky-600 hover:bg-sky-500/20 disabled:opacity-50 dark:text-sky-300"
                      >
                        {busyId === row.id ? "Testing..." : "Test Login"}
                      </button>
                      <button
                        type="button"
                        onClick={() => handleDelete(row.id)}
                        className="rounded border border-rose-500/40 bg-rose-500/10 px-2 py-1 text-xs text-rose-600 hover:bg-rose-500/20 dark:text-rose-300"
                      >
                        Delete
                      </button>
                    </div>
                  </td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>

      {/* Pagination */}
      <div className="flex items-center justify-between text-xs text-muted-foreground">
        <span>
          Showing {items.length} of {total} accounts (Page {page} of {totalPages})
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
