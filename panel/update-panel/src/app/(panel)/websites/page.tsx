"use client"

import { useEffect, useRef, useState, type FormEvent } from "react"
import { Controller, useForm } from "react-hook-form"
import { zodResolver } from "@hookform/resolvers/zod"
import { z } from "zod"
import { PlusIcon } from "lucide-react"
import { toast } from "sonner"

import { useAuth } from "@/components/auth-provider"
import { ChoiceSelect } from "@/components/choice-select"
import { ConfirmDialog } from "@/components/confirm-dialog"
import { DataTable, type DataColumn } from "@/components/data-table"
import { FormOverlay } from "@/components/form-overlay"
import { PageHeader } from "@/components/page-header"
import { SecretTextarea } from "@/components/secret-field"
import { Badge } from "@/components/ui/badge"
import { Checkbox } from "@/components/ui/checkbox"
import { Button } from "@/components/ui/button"
import { Card, CardContent } from "@/components/ui/card"
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field"
import { Input } from "@/components/ui/input"
import { Spinner } from "@/components/ui/spinner"
import { Switch } from "@/components/ui/switch"
import { ToggleGroup, ToggleGroupItem } from "@/components/ui/toggle-group"
import { useResource } from "@/hooks/use-resource"
import {
  deleteWebsite,
  fillButtonNames,
  getSemrushOfficialConfig,
  listTools,
  getWebsite,
  listWebsites,
  saveSemrushOfficialConfig,
  saveTool,
  saveWebsite,
  saveWebsiteSessions,
  saveWebsiteSettings,
} from "@/lib/api/client"
import type { Tool, Website } from "@/lib/api/types"
import { formatLimit, formatReset, limitHint } from "@/lib/format"
import { catalogLimits, perMinuteLabel, toolUsesPerMinute } from "@/lib/tool-limits"
import { useListPage } from "@/lib/page-size"
import { runMutation } from "@/lib/mutate"

const websiteSchema = z.object({
  tool_id: z.string().min(1, "Choose a tool"),
  name: z.string().trim().min(1, "Enter a name"),
  domain: z.string().trim().min(1, "Enter a domain"),
  access_slug: z.string().trim().regex(/^[a-z0-9-]*$/, "Use lowercase letters, numbers, and dashes"),
  secret_key: z.string().trim().min(1, "Enter a handshake secret"),
  session_duration: z.number().int().min(1, "Use at least 1 minute"),
  session_security_enabled: z.boolean(),
})

const toolSchema = z.object({
  name: z.string().trim().min(1, "Enter a tool name"),
  category: z.string().trim().min(1, "Enter a category"),
})

function limitKey(label: string) {
  const key = label.trim().toLowerCase().replace(/[^a-z0-9]+/g, "_").replace(/^_|_$/g, "")
  return key || "limit"
}

type WebsiteValues = z.infer<typeof websiteSchema>
type ToolValues = z.infer<typeof toolSchema>

export default function WebsitesPage() {
  const { session } = useAuth()
  const { page, setPage, pageSize } = useListPage()
  const [query, setQuery] = useState("")
  const { data, loading, reload } = useResource(`${session?.role ?? "none"}-${page}-${pageSize}-${query}`, async () => {
    const [websites, tools] = await Promise.all([
      listWebsites({ page, pageSize, query }),
      listTools(),
    ])
    return { websites, tools }
  })
  const [open, setOpen] = useState(false)
  const [toolOpen, setToolOpen] = useState(false)
  const [editingTool, setEditingTool] = useState<Tool | null>(null)
  const [editing, setEditing] = useState<Website | null>(null)
  const [pendingDelete, setPendingDelete] = useState<Website | null>(null)
  const [deleting, setDeleting] = useState(false)
  const [pickedTool, setPickedTool] = useState("")
  const [selected, setSelected] = useState<number[]>([])
  const [sessionOpen, setSessionOpen] = useState(false)
  const reseller = session?.role !== "master"
  const namesLoaded = useRef(false)

  useEffect(() => {
    if (reseller || namesLoaded.current) return
    namesLoaded.current = true
    void fillButtonNames([]).then((result) => {
      if (result.filled > 0) reload()
    }).catch(() => {})
  }, [reseller, reload])

  useEffect(() => {
    setSelected([])
  }, [query])

  const rows = data?.websites.items ?? []
  const pageIds = rows.map((row) => row.id)
  const allChecked = pageIds.length > 0 && pageIds.every((id) => selected.includes(id))

  const toolName = (toolId: number) => data?.tools.find((tool) => tool.id === toolId)?.name ?? "—"

  const columns: DataColumn<Website>[] = [
    {
      id: "select",
      header: "Select",
      headerCell: () => (
        <Checkbox
          aria-label="Select websites on this page"
          checked={allChecked}
          onCheckedChange={(next) => {
            setSelected((current) => next
              ? [...new Set([...current, ...pageIds])]
              : current.filter((id) => !pageIds.includes(id)))
          }}
        />
      ),
      cell: (row) => (
        <Checkbox
          aria-label={`Select ${row.domain}`}
          checked={selected.includes(row.id)}
          onCheckedChange={(next) => {
            setSelected((current) => next ? [...current, row.id] : current.filter((id) => id !== row.id))
          }}
        />
      ),
    },
    { id: "name", header: "Name", cell: (row) => row.name, sortValue: (row) => row.name },
    { id: "domain", header: "Domain", cell: (row) => row.domain, sortValue: (row) => row.domain },
    { id: "slug", header: "Button", cell: (row) => row.access_slug || "—", sortValue: (row) => row.access_slug ?? "" },
    { id: "session", header: "Session minutes", cell: (row) => row.session_duration, sortValue: (row) => row.session_duration },
    { id: "tool", header: "Tool", cell: (row) => toolName(row.tool_id), sortValue: (row) => toolName(row.tool_id) },
    {
      id: "security",
      header: "Security",
      cell: (row) => (
        <Badge variant={row.session_security_enabled ? "default" : "secondary"}>
          {row.session_security_enabled ? "on" : "off"}
        </Badge>
      ),
      sortValue: (row) => (row.session_security_enabled ? "on" : "off"),
    },
    {
      id: "limits",
      header: "Default limits",
      cell: (row) => {
        const tool = data?.tools.find((item) => item.id === row.tool_id)
        const toolLimits = catalogLimits(tool?.limits)
        if (toolLimits.length === 0) return "None"
        return toolLimits
          .map((definition) => `${definition.label} ${formatLimit(row.default_limits[definition.key] ?? -1)}`)
          .join(" · ")
      },
      sortValue: (row) => Object.values(row.default_limits)[0] ?? 0,
    },
    {
      id: "actions",
      header: "Actions",
      cell: (row) => (
        <div className="flex flex-wrap gap-3">
          <Button variant="outline" size="sm" onClick={() => { setEditing(row); setOpen(true) }}>
            Edit
          </Button>
          {reseller ? null : (
            <Button variant="destructive" size="sm" onClick={() => setPendingDelete(row)}>
              Delete
            </Button>
          )}
        </div>
      ),
    },
  ]

  return (
    <>
      <PageHeader
        title="Website Domains"
        description={reseller
          ? "Your websites only. Change how long a session stays open, and the default limits already set on the tool."
          : "Each website is one public tool domain. Handshake secrets stay masked in this form until revealed."}
        action={
          <div className="flex flex-wrap gap-2">
            <Button variant="outline" disabled={selected.length === 0} onClick={() => setSessionOpen(true)}>
              Set session on {selected.length === 0 ? "selected" : selected.length}
            </Button>
            {reseller ? null : (
              <Button onClick={() => { setEditing(null); setOpen(true) }}>
                <PlusIcon data-icon="inline-start" />
                New website
              </Button>
            )}
          </div>
        }
      />
      <Field className="max-w-sm">
        <FieldLabel htmlFor="website-search">Search</FieldLabel>
        <Input
          id="website-search"
          value={query}
          placeholder="Name or domain"
          onChange={(event) => {
            setQuery(event.target.value)
            setPage(1)
          }}
        />
      </Field>
      <Card>
        <CardContent>
          <DataTable
            rows={rows}
            columns={columns}
            rowKey={(row) => row.id}
            loading={loading}
            resetKey={`${query}-${page}`}
            paging={{
              page: data?.websites.page ?? page,
              total: data?.websites.total ?? 0,
              pageSize,
              onPageChange: setPage,
            }}
            emptyTitle={query ? "No matches" : "No websites"}
            emptyDescription={reseller ? "No websites are assigned to this account." : "Add a domain before mapping accounts onto it."}
          />
        </CardContent>
      </Card>
      <FormOverlay
        open={open}
        onOpenChange={setOpen}
        title={reseller ? "Session and limits" : editing ? "Edit website" : "New website"}
        description={reseller
          ? "Name, domain, and handshake stay as the master set them."
          : "The handshake secret is masked until you reveal it."}
      >
        {open && reseller && editing ? (
          <SiteSettingsForm
            key={editing.id}
            website={editing}
            tools={data?.tools ?? []}
            onDone={async () => {
              setOpen(false)
              reload()
            }}
          />
        ) : null}
        {open && !reseller ? (
          <WebsiteForm
            key={editing?.id ?? "new"}
            website={editing}
            tools={data?.tools ?? []}
            preferredToolId={pickedTool}
            onAddTool={() => {
              setEditingTool(null)
              setToolOpen(true)
            }}
            onEditTool={(tool) => {
              setEditingTool(tool)
              setToolOpen(true)
            }}
            onDone={async () => {
              setOpen(false)
              setPickedTool("")
              reload()
            }}
          />
        ) : null}
      </FormOverlay>
      <FormOverlay
        open={sessionOpen}
        onOpenChange={setSessionOpen}
        title="Set session time"
        description={`Applies one session length to the ${selected.length} selected websites.`}
      >
        {sessionOpen ? (
          <SessionBulkForm
            key={selected.join(",")}
            websiteIds={selected}
            onDone={async () => {
              setSessionOpen(false)
              setSelected([])
              reload()
            }}
          />
        ) : null}
      </FormOverlay>
      <FormOverlay
        open={toolOpen}
        onOpenChange={(next) => {
          setToolOpen(next)
          if (!next) setEditingTool(null)
        }}
        title={editingTool ? "Edit tool" : "Add tool"}
        description={editingTool ? "Add or change this tool's limit meters. Existing meter keys stay put." : "Add a catalog entry, then attach a website domain to it."}
      >
        {toolOpen ? (
          <ToolForm
            key={editingTool?.id ?? "new-tool"}
            tool={editingTool}
            onDone={async (tool) => {
              setPickedTool(String(tool.id))
              setToolOpen(false)
              reload()
            }}
          />
        ) : null}
      </FormOverlay>
      <ConfirmDialog
        open={Boolean(pendingDelete)}
        onOpenChange={(next) => { if (!next) setPendingDelete(null) }}
        title="Delete website"
        description={pendingDelete ? `Delete ${pendingDelete.name}? Accounts on it must be removed first.` : ""}
        confirmLabel="Delete"
        pending={deleting}
        onConfirm={() => {
          if (!pendingDelete) return
          setDeleting(true)
          void runMutation(() => deleteWebsite(pendingDelete.id), "Website deleted").then((ok) => {
            setDeleting(false)
            if (ok) {
              setPendingDelete(null)
              reload()
            }
          })
        }}
      />
    </>
  )
}

function SiteSettingsForm({
  website,
  tools,
  onDone,
}: {
  website: Website
  tools: Tool[]
  onDone: () => Promise<void>
}) {
  const tool = tools.find((item) => item.id === website.tool_id)
  const limits = catalogLimits(tool?.limits)
  const showPerMinute = toolUsesPerMinute(tool?.name) || toolUsesPerMinute(website.name)
  const [minutes, setMinutes] = useState(String(website.session_duration || 30))
  const [defaults, setDefaults] = useState<Record<string, number>>(() => {
    const next: Record<string, number> = {}
    for (const definition of limits) next[definition.key] = website.default_limits[definition.key] ?? -1
    if (showPerMinute) next.per_min_limit = website.default_limits.per_min_limit ?? -1
    return next
  })
  const [error, setError] = useState("")
  const [pending, setPending] = useState(false)
  const isSemrushSite = website.name.toLowerCase().includes("semrush") && !website.name.toLowerCase().includes("recloud")
  const isAhrefsSite = (tool?.name ?? website.name).toLowerCase().includes("ahrefs")
  const [autoLoginSlots, setAutoLoginSlots] = useState("1")

  useEffect(() => {
    if (!isSemrushSite) return
    void getSemrushOfficialConfig(website.id)
      .then((res) => setAutoLoginSlots(String(res.auto_login_slots ?? 1)))
      .catch(() => {})
  }, [isSemrushSite, website.id])

  async function onSubmit(event: FormEvent) {
    event.preventDefault()
    const sessionDuration = Number(minutes)
    if (!Number.isInteger(sessionDuration) || sessionDuration < 1) {
      setError("Use at least 1 minute")
      return
    }
    const perMin = Number(defaults.per_min_limit ?? -1)
    if (showPerMinute && (!Number.isInteger(perMin) || perMin < -1)) {
      setError("Per-minute limit must be -1 (unlimited), 0 (block), or a positive number")
      return
    }
    setPending(true)
    setError("")
    const ok = await runMutation(
      async () => {
        await saveWebsiteSettings({
          id: website.id,
          session_duration: sessionDuration,
          default_limits: showPerMinute ? { ...defaults, per_min_limit: perMin } : defaults,
        })
        if (isSemrushSite) {
          await saveSemrushOfficialConfig(website.id, Number(autoLoginSlots))
        }
      },
      "Website updated",
    )
    setPending(false)
    if (ok) await onDone()
  }

  return (
    <form onSubmit={onSubmit}>
      <FieldGroup>
        <Field>
          <FieldLabel>Domain</FieldLabel>
          <Input value={website.domain} readOnly />
        </Field>
        <Field data-invalid={Boolean(error) || undefined}>
          <FieldLabel htmlFor="reseller-session">Session duration minutes</FieldLabel>
          <Input id="reseller-session" type="number" min={1} value={minutes} onChange={(event) => setMinutes(event.target.value)} />
          {error ? <FieldError>{error}</FieldError> : null}
        </Field>
        {isSemrushSite && (
          <Field>
            <FieldLabel>Email Auto-Login Servers</FieldLabel>
            <ChoiceSelect
              value={autoLoginSlots}
              onValueChange={setAutoLoginSlots}
              items={[
                { value: "0", label: "0 (Off)" },
                { value: "1", label: "1 Active Server (Recommended)" },
                { value: "2", label: "2 Active Servers" },
                { value: "3", label: "3 Active Servers" },
                { value: "4", label: "4 Active Servers" },
                { value: "5", label: "5 Active Servers" },
              ]}
            />
            <FieldDescription>How many email/password Pool Accounts stay logged in simultaneously for this website.</FieldDescription>
          </Field>
        )}
        {showPerMinute ? (
        <Field>
          <FieldLabel htmlFor="reseller-per-min">{perMinuteLabel(tool?.name ?? website.name)}</FieldLabel>
          <Input
            id="reseller-per-min"
            type="number"
            min={-1}
            value={defaults.per_min_limit ?? -1}
            onChange={(event) =>
              setDefaults((current) => ({ ...current, per_min_limit: Number(event.target.value) }))
            }
          />
          <FieldDescription>
            {isAhrefsSite
              ? "Most credits one user can spend in any 60 seconds (counted even when the answer comes from the cache). -1 unlimited, 0 blocks."
              : "Rate limit shown as \"Per min\" on the tool. -1 unlimited, 0 blocks, positive number is the cap."}
          </FieldDescription>
        </Field>
        ) : null}
        {limits.length === 0 ? (
          <Field>
            <FieldLabel>Default limits</FieldLabel>
            <FieldDescription>This tool has no limits.</FieldDescription>
          </Field>
        ) : limits.map((definition) => (
          <Field key={definition.key}>
            <FieldLabel htmlFor={`reseller-limit-${definition.key}`}>
              {definition.label} · {formatReset(definition.reset_days)}
            </FieldLabel>
            <Input
              id={`reseller-limit-${definition.key}`}
              type="number"
              min={-1}
              value={defaults[definition.key] ?? -1}
              onChange={(event) => setDefaults((current) => ({ ...current, [definition.key]: Number(event.target.value) }))}
            />
            <FieldDescription>{limitHint(defaults[definition.key] ?? -1)}</FieldDescription>
          </Field>
        ))}
        <Button type="submit" disabled={pending}>
          {pending ? <Spinner data-icon="inline-start" /> : null}
          Save
        </Button>
      </FieldGroup>
    </form>
  )
}

function SessionBulkForm({
  websiteIds,
  onDone,
}: {
  websiteIds: number[]
  onDone: () => Promise<void>
}) {
  const [minutes, setMinutes] = useState("120")
  const [error, setError] = useState("")
  const [pending, setPending] = useState(false)

  async function onSubmit(event: FormEvent) {
    event.preventDefault()
    const sessionDuration = Number(minutes)
    if (!Number.isInteger(sessionDuration) || sessionDuration < 1) {
      setError("Use at least 1 minute")
      return
    }
    if (websiteIds.length === 0) {
      setError("Select at least one website")
      return
    }
    setPending(true)
    setError("")
    try {
      const result = await saveWebsiteSessions({ website_ids: websiteIds, session_duration: sessionDuration })
      toast.success(`Session time updated on ${result.updated} websites`)
      await onDone()
    } catch (caught) {
      toast.error(caught instanceof Error ? caught.message : "Something went wrong")
    } finally {
      setPending(false)
    }
  }

  return (
    <form onSubmit={onSubmit}>
      <FieldGroup>
        <Field data-invalid={Boolean(error) || undefined}>
          <FieldLabel htmlFor="bulk-session">Session duration minutes</FieldLabel>
          <Input id="bulk-session" type="number" min={1} value={minutes} onChange={(event) => setMinutes(event.target.value)} />
          <FieldDescription>How long a login stays open on the selected domains.</FieldDescription>
          {error ? <FieldError>{error}</FieldError> : null}
        </Field>
        <Button type="submit" disabled={pending}>
          {pending ? <Spinner data-icon="inline-start" /> : null}
          Update {websiteIds.length} websites
        </Button>
      </FieldGroup>
    </form>
  )
}

function WebsiteForm({
  website,
  tools,
  preferredToolId,
  onAddTool,
  onEditTool,
  onDone,
}: {
  website: Website | null
  tools: Tool[]
  preferredToolId: string
  onAddTool: () => void
  onEditTool: (tool: Tool) => void
  onDone: () => Promise<void>
}) {
  const form = useForm<WebsiteValues>({
    resolver: zodResolver(websiteSchema),
    defaultValues: {
      tool_id: preferredToolId || (website ? String(website.tool_id) : tools[0] ? String(tools[0].id) : ""),
      name: website?.name ?? "",
      domain: website?.domain ?? "",
      access_slug: website?.access_slug ?? "",
      secret_key: website?.secret_key ?? "",
      session_duration: website?.session_duration ?? 30,
      session_security_enabled: website?.session_security_enabled ?? true,
    },
  })
  const [secretReady, setSecretReady] = useState(!website)
  const watchedToolId = form.watch("tool_id")
  const selectedTool = tools.find((tool) => String(tool.id) === watchedToolId)
  const selectedLimits = catalogLimits(selectedTool?.limits)
  const showPerMinute = toolUsesPerMinute(selectedTool?.name)
  const [defaults, setDefaults] = useState<Record<string, number>>(() => ({
    ...(website?.default_limits ?? {}),
    per_min_limit: website?.default_limits?.per_min_limit ?? -1,
  }))

  useEffect(() => {
    if (preferredToolId) form.setValue("tool_id", preferredToolId)
  }, [form, preferredToolId])

  useEffect(() => {
    if (!website) return
    let cancel = false
    getWebsite(website.id)
      .then((full) => {
        if (cancel) return
        form.setValue("secret_key", full.secret_key)
        setSecretReady(true)
      })
      .catch(() => {
        if (!cancel) setSecretReady(false)
      })
    return () => {
      cancel = true
    }
  }, [form, website])

  useEffect(() => {
    setDefaults((current) => {
      const next = { ...current }
      for (const definition of catalogLimits(selectedTool?.limits)) {
        if (next[definition.key] === undefined) next[definition.key] = website?.default_limits[definition.key] ?? -1
      }
      if (showPerMinute && next.per_min_limit === undefined) next.per_min_limit = website?.default_limits?.per_min_limit ?? -1
      return next
    })
  }, [selectedTool, showPerMinute, website])

  const errors = form.formState.errors
  const isSemrushEdit = Boolean(website && website.name.toLowerCase().includes("semrush") && !website.name.toLowerCase().includes("recloud"))
  const [masterAutoSlots, setMasterAutoSlots] = useState("1")

  useEffect(() => {
    if (!isSemrushEdit || !website) return
    void getSemrushOfficialConfig(website.id)
      .then((res) => setMasterAutoSlots(String(res.auto_login_slots ?? 1)))
      .catch(() => {})
  }, [isSemrushEdit, website])

  async function onSubmit(values: WebsiteValues) {
    if (website && !secretReady) return
    const perMin = Number(defaults.per_min_limit ?? -1)
    if (showPerMinute && (!Number.isInteger(perMin) || perMin < -1)) {
      toast.error("Per-minute limit must be -1 (unlimited), 0 (block), or a positive number")
      return
    }
    const ok = await runMutation(
      async () => {
        await saveWebsite({
          id: website?.id,
          tool_id: Number(values.tool_id),
          name: values.name,
          domain: values.domain,
          access_slug: values.access_slug,
          secret_key: values.secret_key,
          session_duration: website ? values.session_duration : 30,
          default_limits: {
            ...Object.fromEntries(
              selectedLimits.map((definition) => [definition.key, defaults[definition.key] ?? -1]),
            ),
            ...(showPerMinute ? { per_min_limit: perMin } : {}),
          },
          session_security_enabled: values.session_security_enabled,
        })
        if (isSemrushEdit && website) {
          await saveSemrushOfficialConfig(website.id, Number(masterAutoSlots))
        }
      },
      website ? "Website updated" : "Website saved"
    )
    if (ok) await onDone()
  }

  return (
    <form onSubmit={form.handleSubmit(onSubmit)}>
      <FieldGroup>
        <Field data-invalid={Boolean(errors.tool_id) || undefined}>
          <FieldLabel htmlFor="tool_id">Tool</FieldLabel>
          <Controller
            control={form.control}
            name="tool_id"
            render={({ field }) => (
              <ChoiceSelect
                id="tool_id"
                value={field.value}
                onValueChange={field.onChange}
                items={tools.map((tool) => ({ label: tool.name, value: String(tool.id) }))}
              />
            )}
          />
          <div className="flex flex-wrap gap-3">
            <Button type="button" variant="outline" onClick={onAddTool}>
              <PlusIcon data-icon="inline-start" />
              Add tool to catalog
            </Button>
            {selectedTool ? (
              <Button type="button" variant="outline" onClick={() => onEditTool(selectedTool)}>
                Edit tool
              </Button>
            ) : null}
          </div>
          <FieldError errors={[errors.tool_id]} />
        </Field>
        <Field data-invalid={Boolean(errors.name) || undefined}>
          <FieldLabel htmlFor="name">Name</FieldLabel>
          <Input id="name" aria-invalid={Boolean(errors.name) || undefined} {...form.register("name")} />
          <FieldError errors={[errors.name]} />
        </Field>
        <Field data-invalid={Boolean(errors.domain) || undefined}>
          <FieldLabel htmlFor="domain">Domain</FieldLabel>
          <Input id="domain" aria-invalid={Boolean(errors.domain) || undefined} {...form.register("domain")} />
          <FieldError errors={[errors.domain]} />
        </Field>
        <Field data-invalid={Boolean(errors.access_slug) || undefined}>
          <FieldLabel htmlFor="access_slug">Button name</FieldLabel>
          <Input id="access_slug" placeholder="refs" aria-invalid={Boolean(errors.access_slug) || undefined} {...form.register("access_slug")} />
          <FieldDescription>The aMember button uses this name, for example ?tool=refs.</FieldDescription>
          <FieldError errors={[errors.access_slug]} />
        </Field>
        <Field data-invalid={Boolean(errors.secret_key) || undefined}>
          <FieldLabel htmlFor="secret_key">Handshake secret</FieldLabel>
          <Controller
            control={form.control}
            name="secret_key"
            render={({ field }) => (
              <SecretTextarea id="secret_key" value={field.value} onChange={field.onChange} invalid={Boolean(errors.secret_key)} />
            )}
          />
          <FieldError errors={[errors.secret_key]} />
        </Field>
        <Field data-invalid={Boolean(errors.session_duration) || undefined}>
          <FieldLabel htmlFor="session_duration">Session duration minutes</FieldLabel>
          <Input id="session_duration" type="number" aria-invalid={Boolean(errors.session_duration) || undefined} {...form.register("session_duration", { valueAsNumber: true })} />
          <FieldError errors={[errors.session_duration]} />
        </Field>
        {isSemrushEdit && (
          <Field>
            <FieldLabel>Email Auto-Login Servers</FieldLabel>
            <ChoiceSelect
              value={masterAutoSlots}
              onValueChange={setMasterAutoSlots}
              items={[
                { value: "0", label: "0 (Off)" },
                { value: "1", label: "1 Active Server (Recommended)" },
                { value: "2", label: "2 Active Servers" },
                { value: "3", label: "3 Active Servers" },
                { value: "4", label: "4 Active Servers" },
                { value: "5", label: "5 Active Servers" },
              ]}
            />
            <FieldDescription>How many email/password Pool Accounts stay logged in simultaneously for this website.</FieldDescription>
          </Field>
        )}
        {showPerMinute ? (
        <Field>
          <FieldLabel htmlFor="per_min_limit">{perMinuteLabel(selectedTool?.name)}</FieldLabel>
          <Input
            id="per_min_limit"
            type="number"
            min={-1}
            value={defaults.per_min_limit ?? -1}
            onChange={(event) =>
              setDefaults((current) => ({ ...current, per_min_limit: Number(event.target.value) }))
            }
          />
          <FieldDescription>
            {(selectedTool?.name ?? "").toLowerCase().includes("ahrefs")
              ? "Most credits one user can spend in any 60 seconds. -1 unlimited, 0 blocks."
              : "Rate limit shown as \"Per min\" on the tool. -1 unlimited, 0 blocks, positive number is the cap."}
          </FieldDescription>
        </Field>
        ) : null}
        {selectedLimits.length === 0 ? (
          <Field>
            <FieldLabel>Default limits</FieldLabel>
            <FieldDescription>This tool has no limits.</FieldDescription>
          </Field>
        ) : (
          selectedLimits.map((definition) => (
            <Field key={definition.key}>
              <FieldLabel htmlFor={`default-${definition.key}`}>
                {definition.label} · {formatReset(definition.reset_days)}
              </FieldLabel>
              <Input
                id={`default-${definition.key}`}
                type="number"
                min={-1}
                value={defaults[definition.key] ?? -1}
                onChange={(event) =>
                  setDefaults((current) => ({ ...current, [definition.key]: Number(event.target.value) }))
                }
              />
              <FieldDescription>{limitHint(defaults[definition.key] ?? -1)}</FieldDescription>
            </Field>
          ))
        )}
        <Field orientation="horizontal">
          <Controller
            control={form.control}
            name="session_security_enabled"
            render={({ field }) => (
              <Switch id="session_security_enabled" checked={field.value} onCheckedChange={field.onChange} />
            )}
          />
          <FieldLabel htmlFor="session_security_enabled">Session security</FieldLabel>
        </Field>
        <Button type="submit" disabled={form.formState.isSubmitting || !secretReady}>
          {form.formState.isSubmitting ? <Spinner data-icon="inline-start" /> : null}
          Save website
        </Button>
      </FieldGroup>
    </form>
  )
}

type LimitRow = { key: string; label: string; reset_days: number }

function ToolForm({ tool, onDone }: { tool: Tool | null; onDone: (tool: Tool) => Promise<void> }) {
  const form = useForm<ToolValues>({
    resolver: zodResolver(toolSchema),
    defaultValues: { name: tool?.name ?? "", category: tool?.category ?? "" },
  })
  const [limits, setLimits] = useState<LimitRow[]>(
    tool && Array.isArray(tool.limits)
      ? tool.limits.map((item) => ({ key: item.key, label: item.label, reset_days: item.reset_days }))
      : [{ key: "", label: "Credits", reset_days: 1 }],
  )
  const errors = form.formState.errors

  async function onSubmit(values: ToolValues) {
    if (limits.some((item) => !item.label.trim())) {
      const { toast } = await import("sonner")
      toast.error("Each limit needs a label")
      return
    }
    if (limits.some((item) => !Number.isInteger(item.reset_days) || item.reset_days < 1 || item.reset_days > 365)) {
      const { toast } = await import("sonner")
      toast.error("Reset days must be from 1 to 365")
      return
    }
    try {
      const seen = new Set<string>()
      const toolSaved = await saveTool({
        id: tool?.id,
        ...values,
        limits: limits.map((item) => {
          let key = item.key || limitKey(item.label)
          while (seen.has(key)) key = `${key}_2`
          seen.add(key)
          return { key, label: item.label.trim(), reset_days: item.reset_days }
        }),
      })
      const { toast } = await import("sonner")
      toast.success(tool ? "Tool updated" : "Tool added")
      await onDone(toolSaved)
    } catch (error) {
      const { toast } = await import("sonner")
      toast.error(error instanceof Error ? error.message : "Could not save the tool")
    }
  }

  return (
    <form onSubmit={form.handleSubmit(onSubmit)}>
      <FieldGroup>
        <Field data-invalid={Boolean(errors.name) || undefined}>
          <FieldLabel htmlFor="tool_name">Name</FieldLabel>
          <Input id="tool_name" aria-invalid={Boolean(errors.name) || undefined} {...form.register("name")} />
          <FieldError errors={[errors.name]} />
        </Field>
        <Field data-invalid={Boolean(errors.category) || undefined}>
          <FieldLabel htmlFor="category">Category</FieldLabel>
          <Input id="category" aria-invalid={Boolean(errors.category) || undefined} {...form.register("category")} />
          <FieldError errors={[errors.category]} />
        </Field>
        {limits.map((item, index) => (
          <Field key={index}>
            <FieldLabel htmlFor={`limit-label-${index}`}>Limit {index + 1} label</FieldLabel>
            <Input
              id={`limit-label-${index}`}
              value={item.label}
              onChange={(event) =>
                setLimits((current) => current.map((row, rowIndex) => (rowIndex === index ? { ...row, label: event.target.value } : row)))
              }
            />
            <FieldLabel htmlFor={`reset-days-${index}`}>Resets every (days)</FieldLabel>
            <Input
              id={`reset-days-${index}`}
              type="number"
              min={1}
              max={365}
              value={item.reset_days}
              onChange={(event) => {
                const next = Number(event.target.value)
                setLimits((current) => current.map((row, rowIndex) => (rowIndex === index ? { ...row, reset_days: next } : row)))
              }}
            />
            <ToggleGroup
              spacing={2}
              value={item.reset_days === 1 || item.reset_days === 7 || item.reset_days === 30 ? [String(item.reset_days)] : []}
              onValueChange={(values) => {
                const next = Number(values[values.length - 1])
                if (next === 1 || next === 7 || next === 30) {
                  setLimits((current) => current.map((row, rowIndex) => (rowIndex === index ? { ...row, reset_days: next } : row)))
                }
              }}
            >
              <ToggleGroupItem value="1">1 day</ToggleGroupItem>
              <ToggleGroupItem value="7">7 days</ToggleGroupItem>
              <ToggleGroupItem value="30">30 days</ToggleGroupItem>
            </ToggleGroup>
            <Button
              type="button"
              variant="outline"
              className="self-start"
              onClick={() => setLimits((current) => current.filter((_, rowIndex) => rowIndex !== index))}
            >
              Remove limit
            </Button>
          </Field>
        ))}
        {limits.length < 2 ? (
          <Button
            type="button"
            variant="outline"
            className="self-start"
            onClick={() =>
              setLimits((current) => [
                ...current,
                { key: `limit_${Date.now()}`, label: "", reset_days: 1 },
              ])
            }
          >
            Add limit
          </Button>
        ) : null}
        <FieldDescription>A tool can have no limits, one limit, or two. Clearing both is allowed.</FieldDescription>
        <Button type="submit" disabled={form.formState.isSubmitting}>
          {form.formState.isSubmitting ? <Spinner data-icon="inline-start" /> : null}
          Save tool
        </Button>
      </FieldGroup>
    </form>
  )
}
