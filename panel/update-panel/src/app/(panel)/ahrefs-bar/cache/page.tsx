"use client"

import { useCallback, useEffect, useState } from "react"
import { Trash2Icon } from "lucide-react"

import { useAuth } from "@/components/auth-provider"
import { PageHeader } from "@/components/page-header"
import { Button } from "@/components/ui/button"
import { Card, CardContent } from "@/components/ui/card"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { deleteAhrefsBarCache, listAhrefsBarCache } from "@/lib/api/client"
import type { AhrefsBarCacheEntry } from "@/lib/api/types"

function formatWhen(unix: number) {
  if (!unix) return "—"
  try {
    return new Date(unix * 1000).toLocaleString(undefined, {
      month: "short",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
    })
  } catch {
    return "—"
  }
}

function CacheTab({
  kind,
  isMaster,
}: {
  kind: "url" | "keyword"
  isMaster: boolean
}) {
  const [query, setQuery] = useState("")
  const [country, setCountry] = useState("us")
  const [appliedQ, setAppliedQ] = useState("")
  const [appliedCountry, setAppliedCountry] = useState("us")
  const [items, setItems] = useState<AhrefsBarCacheEntry[]>([])
  const [cursor, setCursor] = useState("")
  const [nextCursor, setNextCursor] = useState("")
  const [mode, setMode] = useState("")
  const [enabled, setEnabled] = useState(true)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState("")
  const [deleting, setDeleting] = useState<string | null>(null)

  const load = useCallback(
    async (opts?: { q?: string; country?: string; cursor?: string; append?: boolean }) => {
      setLoading(true)
      setError("")
      try {
        const q = opts?.q ?? appliedQ
        const co = opts?.country ?? appliedCountry
        const cur = opts?.cursor ?? ""
        const data = await listAhrefsBarCache({
          kind,
          q: q || undefined,
          country: kind === "keyword" && q ? co : undefined,
          cursor: q ? undefined : cur || undefined,
          limit: 50,
        })
        setEnabled(data.enabled !== false)
        setMode(data.mode || "")
        setNextCursor(data.next_cursor || "")
        if (!opts?.append) {
          setCursor(cur)
          setItems(data.items || [])
        } else {
          setItems((prev) => [...prev, ...(data.items || [])])
        }
        if (data.error) setError(data.error)
      } catch (e) {
        setError(e instanceof Error ? e.message : "Failed to load cache")
        if (!opts?.append) setItems([])
      } finally {
        setLoading(false)
      }
    },
    [appliedCountry, appliedQ, kind],
  )

  useEffect(() => {
    void load({ q: "", cursor: "" })
    // initial browse only once per tab mount
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [kind])

  const onSearch = () => {
    const q = query.trim()
    const co = country.trim() || "us"
    setAppliedQ(q)
    setAppliedCountry(co)
    setCursor("")
    void load({ q, country: co, cursor: "" })
  }

  const onClearSearch = () => {
    setQuery("")
    setAppliedQ("")
    setCursor("")
    void load({ q: "", cursor: "" })
  }

  const onMore = () => {
    if (!nextCursor || appliedQ) return
    setCursor(nextCursor)
    void load({ q: "", cursor: nextCursor, append: true })
  }

  const onDelete = async (row: AhrefsBarCacheEntry) => {
    if (!isMaster) return
    const label = row.display || row.key || row.hex
    if (!window.confirm(`Delete cache entry?\n${label}`)) return
    const id = row.hex || row.key
    setDeleting(id)
    try {
      // Prefer shard+hex so keyword keys with embedded NUL never break query strings.
      await deleteAhrefsBarCache({
        kind,
        hex: row.hex,
        shard: row.shard,
      })
      setItems((prev) => prev.filter((x) => x.hex !== row.hex))
    } catch (e) {
      setError(e instanceof Error ? e.message : "Delete failed")
    } finally {
      setDeleting(null)
    }
  }

  const placeholder =
    kind === "url"
      ? "Exact domain or URL (example.com)"
      : "Exact keyword (or uk|keyword)"

  return (
    <div className="space-y-4">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
        {kind === "keyword" && (
          <div className="w-full sm:w-24">
            <div className="mb-1 text-xs text-muted-foreground">Country</div>
            <Input
              value={country}
              onChange={(e) => setCountry(e.target.value)}
              placeholder="us"
              onKeyDown={(e) => e.key === "Enter" && onSearch()}
            />
          </div>
        )}
        <div className="min-w-0 flex-1">
          <div className="mb-1 text-xs text-muted-foreground">
            Exact search (fast). Empty = browse page by page.
          </div>
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={placeholder}
            onKeyDown={(e) => e.key === "Enter" && onSearch()}
          />
        </div>
        <div className="flex gap-2">
          <Button type="button" onClick={onSearch} disabled={loading}>
            Search
          </Button>
          {appliedQ ? (
            <Button type="button" variant="outline" onClick={onClearSearch} disabled={loading}>
              Clear
            </Button>
          ) : null}
        </div>
      </div>

      <p className="text-sm text-muted-foreground">
        {enabled === false
          ? "File cache is off on bar-api."
          : mode === "lookup"
            ? appliedQ
              ? `Lookup for “${appliedQ}”.`
              : "Lookup mode."
            : "Browsing shards (50 at a time — never loads the full corpus)."}
        {" "}
        New writes store a readable key; older packed rows may show a hash stub until re-fetched.
      </p>

      {error ? <p className="text-sm text-destructive">{error}</p> : null}

      {loading && items.length === 0 ? (
        <div className="flex justify-center py-12">
          <Spinner />
        </div>
      ) : items.length === 0 ? (
        <Card>
          <CardContent className="py-10 text-center text-sm text-muted-foreground">
            No cache entries for this view.
          </CardContent>
        </Card>
      ) : (
        <div className="overflow-x-auto rounded-xl border">
          <table className="w-full min-w-[640px] text-left text-sm">
            <thead className="border-b bg-muted/40 text-muted-foreground">
              <tr>
                <th className="px-3 py-2 font-medium">{kind === "url" ? "Domain / URL" : "Keyword"}</th>
                <th className="px-3 py-2 font-medium">Fetched</th>
                <th className="px-3 py-2 font-medium">Last used</th>
                <th className="px-3 py-2 font-medium">Source</th>
                <th className="px-3 py-2 font-medium">Size</th>
                {isMaster ? <th className="px-3 py-2 font-medium"> </th> : null}
              </tr>
            </thead>
            <tbody>
              {items.map((row) => (
                <tr key={row.hex} className="border-b last:border-0">
                  <td className="px-3 py-2 font-mono text-xs break-all">{row.display || row.key || row.hex}</td>
                  <td className="px-3 py-2 whitespace-nowrap">{formatWhen(row.fetched_at)}</td>
                  <td className="px-3 py-2 whitespace-nowrap">{formatWhen(row.last_used)}</td>
                  <td className="px-3 py-2">{row.source || "—"}</td>
                  <td className="px-3 py-2 tabular-nums">{row.approx_bytes || 0} B</td>
                  {isMaster ? (
                    <td className="px-3 py-2 text-right">
                      <Button
                        type="button"
                        size="sm"
                        variant="ghost"
                        disabled={deleting === (row.hex || row.key)}
                        onClick={() => void onDelete(row)}
                        aria-label="Delete"
                      >
                        <Trash2Icon className="size-4 text-destructive" />
                      </Button>
                    </td>
                  ) : null}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {!appliedQ && nextCursor ? (
        <div className="flex justify-center">
          <Button type="button" variant="outline" disabled={loading} onClick={onMore}>
            {loading ? "Loading…" : "Load more"}
          </Button>
        </div>
      ) : null}
      {!appliedQ && cursor && !nextCursor && items.length > 0 ? (
        <p className="text-center text-xs text-muted-foreground">End of browse.</p>
      ) : null}
    </div>
  )
}

export default function AhrefsBarCachePage() {
  const { session } = useAuth()
  const isMaster = session?.role === "master"
  const [tab, setTab] = useState("domains")

  return (
    <>
      <PageHeader
        title="File cache"
        description="Shared server backup of domain and keyword toolbar metrics. Exact search is O(1); browse loads 50 rows at a time so the panel stays fast."
      />
      <Tabs value={tab} onValueChange={setTab}>
        <TabsList>
          <TabsTrigger value="domains">Domains</TabsTrigger>
          <TabsTrigger value="keywords">Keywords</TabsTrigger>
        </TabsList>
        <TabsContent value="domains" className="mt-4">
          <CacheTab kind="url" isMaster={!!isMaster} />
        </TabsContent>
        <TabsContent value="keywords" className="mt-4">
          <CacheTab kind="keyword" isMaster={!!isMaster} />
        </TabsContent>
      </Tabs>
      {!isMaster ? (
        <p className="mt-4 text-xs text-muted-foreground">View only — delete is master/admin.</p>
      ) : null}
    </>
  )
}
