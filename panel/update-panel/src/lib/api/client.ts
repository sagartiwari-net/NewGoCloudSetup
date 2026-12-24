import type {
  AccessAlerts,
  AnalyticsSummary,
  BlockedIP,
  HostReport,
  DashboardStats,
  DirectoryUser,
  IpReport,
  IngestLog,
  LiveSession,
  ExtensionEvent,
  LoginEvent,
  LogoutEvent,
  MappedAccount,
  Operator,
  PanelUser,
  ProductMap,
  ProxyEndpoint,
  Role,
  SecurityEvent,
  SpamReport,
  SpamRule,
  SwitchEvent,
  TelegramDelivery,
  TelegramDestination,
  TelegramInboxRow,
  TelegramEvent,
  TelegramRoute,
  TelegramTemplates,
  CookieLink,
  CookieLinkCopy,
  CookieLinkSources,
  AutomationCredential,
  AutomationJob,
  AutomationLog,
  MyAutomationLog,
  MyAutomationTool,
  AutomationOptions,
  AutomationStorageDetail,
  AutomationStorageRow,
  RecloudTool,
  RecloudToolDetail,
  Tool,
  UsageEvent,
  UserAgentProfile,
  UserReport,
  UserReportSecurityRow,
  Violation,
  Website,
  AccessSite,
  AccessReject,
  AhrefsBarOverview,
  AhrefsBarCacheList,
  AhrefsBarAccount,
  AhrefsBarAccountLinkCopy,
  AhrefsBarAccountLinkSources,
  AhrefsBarPortal,
  AhrefsBarSettings,
  AhrefsBarEndpointCost,
  AhrefsBarUserLimit,
  AhrefsBarUsageRow,
  AhrefsBarMeters,
  AhrefsBarUsageUserRow,
  AhrefsBarSession,
} from "@/lib/api/types"

const catalogCache = new Map<string, Promise<unknown>>()

function cachedCatalog<T>(key: string, load: () => Promise<T>): Promise<T> {
  const existing = catalogCache.get(key) as Promise<T> | undefined
  if (existing) return existing
  const pending = load().catch((error: unknown) => {
    catalogCache.delete(key)
    throw error
  })
  catalogCache.set(key, pending)
  return pending
}

export function clearCatalogCache(key?: string) {
  if (!key) {
    catalogCache.clear()
    return
  }
  catalogCache.delete(key)
  if (key === "websites") catalogCache.delete("account-websites")
}

export type Session = {
  username: string
  role: Role
  accountRole?: Role
  token: string
  ahrefs_bar_enabled?: boolean
}

export type Reseller = Operator & {
  status: "active" | "suspended"
  ahrefs_bar_enabled?: boolean
}

export type AccountInput = Omit<
  MappedAccount,
  "id" | "website_name" | "last_used_at" | "failure_count" | "cookie_updated_at"
> & { id?: number }

export type AccountListItem = MappedAccount & {
  latest_ingest_status: "" | "saved" | "failed"
  health?: "ok" | "no_cookie" | "login_failed"
  health_reason?: string
  health_at?: string
}

export type UserInput = {
  id?: number
  website_id: number
  username: string
  status: "active" | "suspended"
  custom_limit_expire_at: string | null
  limit_visibility: "" | "show" | "hide"
  meters: Array<{ key: string; limit: number; used: number }>
}

export type ProductInput = Omit<ProductMap, "id" | "website_name"> & { id?: number }

export type ProxyInput = Omit<ProxyEndpoint, "id" | "created_at"> & { id?: number }

export type WebsiteInput = Omit<Website, "id"> & { id?: number }

export type ToolInput = Omit<Tool, "id"> & { id?: number }

export type ResellerInput = {
  id?: number
  username: string
  password?: string
  status: "active" | "suspended"
  website_ids: number[]
  ahrefs_bar_enabled?: boolean
}

export type Ok = { status: "ok" }

const SESSION_KEY = "update-panel-session"

export function readSessionRaw(): string {
  if (typeof window === "undefined") return ""
  const current = window.localStorage.getItem(SESSION_KEY)
  if (current) return current
  const legacy = window.sessionStorage.getItem(SESSION_KEY)
  if (!legacy) return ""
  window.localStorage.setItem(SESSION_KEY, legacy)
  window.sessionStorage.removeItem(SESSION_KEY)
  return legacy
}

export function readSession(): Session | null {
  const raw = readSessionRaw()
  if (!raw) return null
  try {
    const parsed = JSON.parse(raw) as Session
    if (!parsed.username || (parsed.role !== "master" && parsed.role !== "reseller")) {
      return null
    }
    const accountRole = parsed.accountRole === "master" || parsed.accountRole === "reseller" ? parsed.accountRole : undefined
    return {
      username: parsed.username,
      role: parsed.role,
      accountRole,
      token: parsed.token || "",
      ahrefs_bar_enabled: parsed.role === "master" ? true : !!parsed.ahrefs_bar_enabled,
    }
  } catch {
    return null
  }
}

export function writeSession(session: Session) {
  window.localStorage.setItem(SESSION_KEY, JSON.stringify(session))
  window.sessionStorage.removeItem(SESSION_KEY)
}

export function clearSession() {
  window.localStorage.removeItem(SESSION_KEY)
  window.sessionStorage.removeItem(SESSION_KEY)
}

const API = process.env.NEXT_PUBLIC_PANEL_API ?? "http://127.0.0.1:18090"

async function api<T>(path: string, init?: RequestInit): Promise<T> {
  const token = readSession()?.token
  const response = await fetch(`${API}${path}`, {
    ...init,
    credentials: "include",
    headers: {
      "Content-Type": "application/json",
      ...(token ? { Authorization: `Bearer ${token}` } : {}),
      ...(init?.headers ?? {}),
    },
  })
  const text = await response.text()
  const data = text ? JSON.parse(text) as T & { error?: string } : ({} as T)
  if (response.status === 401 && path !== "/api/login") {
    clearSession()
    window.dispatchEvent(new Event("update-panel-session"))
    if (window.location.pathname !== "/login") {
      window.location.replace("/login")
    }
    return new Promise(() => undefined) as Promise<T>
  }
  if (!response.ok) {
    throw new Error((data as { error?: string }).error || response.statusText)
  }
  return data
}

function qs(query: Record<string, string | number | boolean | undefined>) {
  const params = new URLSearchParams()
  for (const [key, value] of Object.entries(query)) {
    if (value !== undefined && value !== "") params.set(key, String(value))
  }
  const text = params.toString()
  return text ? `?${text}` : ""
}

export async function login(username: string, password: string): Promise<Operator> {
  const operator = await api<Operator & { token?: string }>("/api/login", {
    method: "POST",
    body: JSON.stringify({ username: username.trim(), password }),
  })
  if (!operator.username || (operator.role !== "master" && operator.role !== "reseller")) {
    throw new Error("Sign in failed")
  }
  // Prefer Bearer token from the login body — cookie alone can fail across
  // localhost vs 127.0.0.1 during local dev.
  writeSession({
    username: operator.username,
    role: operator.role,
    accountRole: operator.role,
    token: operator.token || "",
    ahrefs_bar_enabled: operator.role === "master" ? true : !!operator.ahrefs_bar_enabled,
  })
  return operator
}

export async function logout(): Promise<Ok> {
  try {
    await api<Ok>("/api/logout", { method: "POST" })
  } finally {
    clearSession()
  }
  return { status: "ok" }
}

export async function currentOperator(): Promise<Operator> {
  return api<Operator>("/api/me")
}

export async function getDashboard(): Promise<DashboardStats> {
  return api<DashboardStats>("/api/dashboard")
}

export type PageResult<T> = {
  items: T[]
  total: number
  page: number
  pageSize: number
}

export type QuotaRow = {
  user: PanelUser
  events: UsageEvent[]
}

export type AutomateTask = MappedAccount & {
  last_status: "" | "saved" | "failed"
  last_time: string
  last_bytes: number
  last_error: string
}

export async function listAccounts(query: {
  page: number
  pageSize: number
  query: string
  websiteId: number
}): Promise<PageResult<AccountListItem>> {
  return api(`/api/accounts${qs(query)}`)
}

export async function assignAccountsProxy(ids: number[], proxyId: number): Promise<Ok> {
  await api("/api/accounts/proxy", { method: "POST", body: JSON.stringify({ ids, proxy_id: proxyId }) })
  return { status: "ok" }
}

export async function assignAccountsUserAgent(ids: number[], userAgentId: number): Promise<Ok> {
  await api("/api/accounts/user-agent", { method: "POST", body: JSON.stringify({ ids, user_agent_id: userAgentId }) })
  return { status: "ok" }
}

export async function getAccount(id: number): Promise<MappedAccount | null> {
  return api(`/api/accounts/${id}`)
}

export async function saveAccount(input: AccountInput): Promise<Ok> {
  await api("/api/accounts", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function deleteAccount(id: number): Promise<Ok> {
  await api(`/api/accounts${qs({ id })}`, { method: "DELETE" })
  return { status: "ok" }
}

export async function bulkDeleteAccounts(ids: number[]): Promise<{ status: string; deleted: number }> {
  return api("/api/accounts/bulk-delete", { method: "POST", body: JSON.stringify({ ids }) })
}

export async function listCookieLinks(): Promise<{ items: CookieLink[] }> {
  return api("/api/cookie-links")
}

export async function cookieLinkSources(accountId: number): Promise<CookieLinkSources> {
  return api(`/api/cookie-links/sources${qs({ accountId })}`)
}

export async function saveCookieLink(followerAccountId: number, sourceAccountId: number): Promise<CookieLinkCopy> {
  return api("/api/cookie-links", {
    method: "POST",
    body: JSON.stringify({ follower_account_id: followerAccountId, source_account_id: sourceAccountId }),
  })
}

export async function deleteCookieLink(followerAccountId: number): Promise<Ok> {
  await api(`/api/cookie-links${qs({ follower: followerAccountId })}`, { method: "DELETE" })
  return { status: "ok" }
}

export async function listUsers(query: {
  page: number
  pageSize: number
  query: string
  toolId: number
  resellerId: number
  custom: boolean
}): Promise<PageResult<PanelUser>> {
  return api(`/api/users${qs(query)}`)
}

export async function listDirectoryUsers(query: {
  page: number
  pageSize: number
  query: string
  toolId: number
  resellerId: number
}): Promise<PageResult<DirectoryUser>> {
  return api(`/api/directory-users${qs(query)}`)
}

export async function saveUser(input: UserInput): Promise<Ok> {
  await api("/api/users", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function deleteUser(id: number): Promise<Ok> {
  await api(`/api/users${qs({ id })}`, { method: "DELETE" })
  return { status: "ok" }
}

export async function resetUserUsage(id: number): Promise<Ok> {
  await api(`/api/users/${id}/reset`, { method: "POST" })
  return { status: "ok" }
}

export async function listSessions(query: {
  page: number
  pageSize: number
  query: string
  toolId: number
  resellerId: number
}): Promise<PageResult<LiveSession>> {
  return api(`/api/sessions${qs(query)}`)
}

export async function assignSession(sessionId: number, accountId: number): Promise<Ok> {
  await api("/api/sessions/assign", { method: "POST", body: JSON.stringify({ session_id: sessionId, account_id: accountId }) })
  return { status: "ok" }
}

export async function endSession(sessionId: number): Promise<Ok> {
  await api(`/api/sessions${qs({ id: sessionId })}`, { method: "DELETE" })
  return { status: "ok" }
}

export async function listQuota(query: {
  page: number
  pageSize: number
  query: string
  toolId: number
  resellerId: number
}): Promise<PageResult<QuotaRow>> {
  return api(`/api/quota${qs(query)}`)
}

export async function listLogins(query: {
  page: number
  pageSize: number
  query: string
  websiteId: number
}): Promise<PageResult<LoginEvent>> {
  return api(`/api/logins${qs(query)}`)
}

export async function clearLogins(): Promise<Ok> {
  await api("/api/logins", { method: "DELETE" })
  return { status: "ok" }
}

export async function clearSwitches(): Promise<Ok> {
  await api("/api/switches", { method: "DELETE" })
  return { status: "ok" }
}

export async function listSwitches(query: {
  page: number
  pageSize: number
  query: string
  websiteId: number
}): Promise<PageResult<SwitchEvent>> {
  return api(`/api/switches${qs(query)}`)
}

export async function clearLogouts(): Promise<Ok> {
  await api("/api/logouts", { method: "DELETE" })
  return { status: "ok" }
}

export async function listLogouts(query: {
  page: number
  pageSize: number
  query: string
  websiteId: number
}): Promise<PageResult<LogoutEvent>> {
  return api(`/api/logouts${qs(query)}`)
}

export async function listExtensionEvents(query: {
  page: number
  pageSize: number
  query: string
  websiteId: number
  toolKey?: string
  source?: string
}): Promise<PageResult<ExtensionEvent>> {
  return api(`/api/extension-events${qs(query)}`)
}

export async function clearExtensionEvents(): Promise<Ok> {
  await api("/api/extension-events", { method: "DELETE" })
  return { status: "ok" }
}

export async function getAnalyticsSummary(query: {
  websiteId: number
  days: number
  query: string
}): Promise<AnalyticsSummary> {
  return api(`/api/analytics/summary${qs(query)}`)
}

export async function getUserReport(query: {
  username: string
  websiteId?: number
}): Promise<UserReport> {
  return api(`/api/user-report${qs(query)}`)
}

export type UserReportSection = "logins" | "switches" | "extension" | "usage" | "security"

export async function listUserReportEvents(query: {
  section: UserReportSection
  username: string
  websiteId?: number
  page: number
  pageSize: number
}): Promise<PageResult<LoginEvent | SwitchEvent | ExtensionEvent | UsageEvent | UserReportSecurityRow>> {
  return api(`/api/user-report/events${qs(query)}`)
}

export async function getIpReport(query: { ip: string }): Promise<IpReport> {
  return api(`/api/ip-report${qs(query)}`)
}

export async function listAutomateTasks(query: {
  page: number
  pageSize: number
  query: string
  websiteId: number
  status: string
}): Promise<PageResult<AutomateTask>> {
  return api(`/api/automate-tasks${qs(query)}`)
}

export async function listIngestLogs(query: {
  page: number
  pageSize: number
  query: string
  websiteId: number
  status: string
  accountId: number
}): Promise<PageResult<IngestLog>> {
  return api(`/api/ingest-logs${qs(query)}`)
}

export async function listProducts(query: {
  page: number
  pageSize: number
  query: string
  websiteId: number
  resellerId: number
}): Promise<PageResult<ProductMap>> {
  return api(`/api/products${qs(query)}`)
}

export async function bulkProductIDs(input: {
  action: "add" | "remove"
  mapping_ids: number[]
  product_ids: string[]
}): Promise<{ status: string; updated: number; skipped: string[] }> {
  return api("/api/products/bulk", { method: "POST", body: JSON.stringify(input) })
}

export async function saveProduct(input: ProductInput): Promise<Ok> {
  await api("/api/products", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function deleteProduct(id: number): Promise<Ok> {
  await api(`/api/products${qs({ id })}`, { method: "DELETE" })
  return { status: "ok" }
}

export async function listViolations(query: {
  page: number
  pageSize: number
  query: string
  websiteId: number
  resellerId: number
}): Promise<PageResult<Violation>> {
  return api(`/api/violations${qs(query)}`)
}

export async function listSecurity(query: {
  page: number
  pageSize: number
  query: string
  websiteId: number
  eventType: string
}): Promise<PageResult<SecurityEvent>> {
  return api(`/api/security${qs(query)}`)
}

export async function getAccessAlerts(): Promise<AccessAlerts> {
  return api("/api/access-alerts")
}

export async function saveAccessAlerts(input: AccessAlerts): Promise<Ok> {
  await api("/api/access-alerts", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function listHostReports(query: {
  page: number
  pageSize: number
  query: string
  websiteId: number
  type: string
}): Promise<PageResult<HostReport>> {
  return api(`/api/host-reports${qs(query)}`)
}

export async function listBlockedIPs(query: {
  page: number
  pageSize: number
  query: string
  websiteId: number
}): Promise<PageResult<BlockedIP>> {
  return api(`/api/blocked-ips${qs(query)}`)
}

export async function blockIP(input: {
  website_id: number
  client_ip: string
  reason: string
}): Promise<Ok> {
  await api("/api/blocked-ips", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function unblockIP(id: number): Promise<Ok> {
  await api(`/api/blocked-ips${qs({ id })}`, { method: "DELETE" })
  return { status: "ok" }
}

export async function listProxies(query: {
  page: number
  pageSize: number
  query: string
  status: string
}): Promise<PageResult<ProxyEndpoint>> {
  return api(`/api/proxies${qs(query)}`)
}

export function listProxyChoices() {
  return cachedCatalog("proxies", () => listProxies({ page: 1, pageSize: 50, query: "", status: "all" }))
}

export async function saveProxy(input: ProxyInput): Promise<Ok> {
  clearCatalogCache("proxies")
  await api("/api/proxies", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function deleteProxy(id: number): Promise<Ok> {
  clearCatalogCache("proxies")
  await api(`/api/proxies${qs({ id })}`, { method: "DELETE" })
  return { status: "ok" }
}

export type UserAgentInput = {
  id?: number
  name: string
  user_agent: string
}

export async function listUserAgents(query: {
  page: number
  pageSize: number
  query: string
}): Promise<PageResult<UserAgentProfile>> {
  return api(`/api/user-agents${qs(query)}`)
}

export function listAgentChoices() {
  return cachedCatalog("agents", () => listUserAgents({ page: 1, pageSize: 50, query: "" }))
}

export async function saveUserAgent(input: UserAgentInput): Promise<Ok> {
  clearCatalogCache("agents")
  await api("/api/user-agents", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function deleteUserAgent(id: number): Promise<Ok> {
  clearCatalogCache("agents")
  await api(`/api/user-agents${qs({ id })}`, { method: "DELETE" })
  return { status: "ok" }
}

export async function getWebsite(id: number): Promise<Website> {
  return api<Website>(`/api/websites/${id}`)
}

export async function listWebsites(query: {
  page: number
  pageSize: number
  query: string
}): Promise<PageResult<Website>> {
  return api(`/api/websites${qs(query)}`)
}

function mapWebsiteOptions(
  page: { items?: Array<Pick<Website, "id" | "tool_id" | "name" | "domain" | "default_limits" | "access_slug">> },
): Website[] {
  return (page.items ?? []).map((website) => ({
    ...website,
    secret_key: "",
    session_duration: 0,
    session_security_enabled: false,
  }))
}

export function listAllWebsites(): Promise<Website[]> {
  return loadWebsiteChoices()
}

// Product Mapping must see a website the moment a tool creates it. The catalog
// cache is filled by other pages and is not cleared when a proxy inserts a row.
export function listWebsiteChoices(): Promise<Website[]> {
  return loadWebsiteChoices()
}

function loadWebsiteChoices(): Promise<Website[]> {
  return api<{ items: Array<Pick<Website, "id" | "tool_id" | "name" | "domain" | "default_limits" | "access_slug">> }>(
    "/api/websites/options",
  ).then(mapWebsiteOptions)
}

export function listAccountWebsites(): Promise<Website[]> {
  return cachedCatalog("account-websites", async () => {
    const page = await api<{ items: Array<Pick<Website, "id" | "tool_id" | "name" | "domain" | "default_limits" | "access_slug">> }>(
      "/api/websites/options?exclude=recloud",
    )
    return mapWebsiteOptions(page)
  })
}

export async function listRecloud(query: {
  page: number
  pageSize: number
  query: string
  cookie: string
}): Promise<PageResult<RecloudTool>> {
  return api(`/api/recloud${qs(query)}`)
}

export async function getRecloud(websiteId: number): Promise<RecloudToolDetail> {
  return api(`/api/recloud/${websiteId}`)
}

export async function saveRecloud(input: { website_id: number; upstream_url: string; cookie: string }): Promise<Ok> {
  await api("/api/recloud", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export function automationOptions(): Promise<AutomationOptions> {
  return api("/api/automation/options")
}

export async function listAutomationCredentials(query: {
  page: number
  pageSize: number
  query: string
}): Promise<PageResult<AutomationCredential>> {
  return api(`/api/automation/credentials${qs(query)}`)
}

export async function saveAutomationCredential(input: {
  id?: number
  name: string
  provider: string
  username: string
  password?: string
  totp_key?: string
  clear_totp?: boolean
}): Promise<Ok> {
  await api("/api/automation/credentials", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function deleteAutomationCredential(id: number): Promise<Ok> {
  await api(`/api/automation/credentials${qs({ id })}`, { method: "DELETE" })
  return { status: "ok" }
}

export async function listAutomationStorage(query: {
  page: number
  pageSize: number
  query: string
}): Promise<PageResult<AutomationStorageRow>> {
  return api(`/api/automation/storage${qs(query)}`)
}

export async function getAutomationStorage(credentialId: number): Promise<AutomationStorageDetail> {
  return api(`/api/automation/storage/${credentialId}`)
}

export async function saveAutomationStorage(credentialId: number, cookie: string): Promise<Ok> {
  await api("/api/automation/storage", {
    method: "POST",
    body: JSON.stringify({ credential_id: credentialId, cookie }),
  })
  return { status: "ok" }
}

export async function listAutomationJobs(query: {
  page: number
  pageSize: number
  query: string
  state?: "enabled" | "disabled"
}): Promise<PageResult<AutomationJob> & { enabled_count: number; disabled_count: number }> {
  return api(`/api/automation/jobs${qs(query)}`)
}

export async function saveAutomationJob(input: {
  id?: number
  name: string
  provider: string
  credential_id: number
  target_website_id: number
  target_account_id: number
  interval_minutes: number
  enabled: boolean
  wake_website_ids: number[]
  job_kind: "tool" | "session"
}): Promise<Ok> {
  await api("/api/automation/jobs", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function bulkAutomationJobs(input: {
  ids: number[]
  enabled?: boolean
  interval_minutes?: number
}): Promise<{ status: string; updated: number }> {
  return api("/api/automation/jobs/bulk", { method: "POST", body: JSON.stringify(input) })
}

export async function deleteAutomationJob(id: number): Promise<Ok> {
  await api(`/api/automation/jobs${qs({ id })}`, { method: "DELETE" })
  return { status: "ok" }
}

export async function runAutomationJob(id: number): Promise<Ok> {
  await api(`/api/automation/jobs/${id}/run`, { method: "POST" })
  return { status: "ok" }
}

export async function unstickAutomationJobs(): Promise<{ status: string; cleared: number }> {
  return api("/api/automation/jobs/unstick", { method: "POST" })
}

export async function listAutomationLogs(query: {
  page: number
  pageSize: number
  query: string
  jobId?: number
  level?: string
}): Promise<PageResult<AutomationLog>> {
  return api(`/api/automation/logs${qs(query)}`)
}

export async function clearAutomationLogs(): Promise<Ok> {
  await api("/api/automation/logs", { method: "DELETE" })
  return { status: "ok" }
}

export async function saveWebsiteSettings(input: {
  id: number
  session_duration: number
  default_limits: Record<string, number>
}): Promise<Ok> {
  clearCatalogCache("websites")
  await api("/api/websites/settings", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function saveWebsiteSessions(input: {
  website_ids: number[]
  session_duration: number
}): Promise<{ status: string; updated: number }> {
  clearCatalogCache("websites")
  return api("/api/websites/session", { method: "POST", body: JSON.stringify(input) })
}

export async function listAccessSites(): Promise<AccessSite[]> {
  const page = await api<{ items?: AccessSite[] }>("/api/access-sites")
  return page.items ?? []
}

export async function fillButtonNames(websiteIds: number[]): Promise<{ filled: number; items?: Array<{ id: number; name: string; access_slug: string }> }> {
  clearCatalogCache("websites")
  return api("/api/websites/button-names", { method: "POST", body: JSON.stringify({ website_ids: websiteIds }) })
}

export async function saveAccessSite(input: { id?: number; domain?: string; note?: string; enabled?: boolean; website_ids?: number[]; rotate_key?: boolean }): Promise<AccessSite & { status?: string }> {
  return api("/api/access-sites", { method: "POST", body: JSON.stringify(input) })
}

export async function deleteAccessSite(id: number): Promise<Ok> {
  await api(`/api/access-sites${qs({ id })}`, { method: "DELETE" })
  return { status: "ok" }
}

export async function listAccessRejects(query: { page: number; pageSize: number; query: string }): Promise<PageResult<AccessReject>> {
  return api(`/api/access-rejects${qs(query)}`)
}

export async function clearAccessRejects(): Promise<Ok> {
  await api("/api/access-rejects", { method: "DELETE" })
  return { status: "ok" }
}

export async function saveWebsite(input: WebsiteInput): Promise<Ok> {
  clearCatalogCache("websites")
  await api("/api/websites", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function deleteWebsite(id: number): Promise<Ok> {
  clearCatalogCache("websites")
  await api(`/api/websites${qs({ id })}`, { method: "DELETE" })
  return { status: "ok" }
}

export function listTools(): Promise<Tool[]> {
  return cachedCatalog("tools", () => api("/api/tools"))
}

export async function saveTool(input: ToolInput): Promise<Tool> {
  clearCatalogCache("tools")
  return api("/api/tools", { method: "POST", body: JSON.stringify(input) })
}

export async function listResellers(query: {
  page: number
  pageSize: number
  query: string
  status: string
}): Promise<PageResult<Reseller>> {
  return api(`/api/resellers${qs(query)}`)
}

export function listResellerChoices() {
  return cachedCatalog("resellers", () => listResellers({ page: 1, pageSize: 50, query: "", status: "all" }))
}

export async function saveReseller(input: ResellerInput): Promise<Ok> {
  clearCatalogCache("resellers")
  await api("/api/resellers", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function deleteReseller(id: number): Promise<Ok> {
  clearCatalogCache("resellers")
  await api(`/api/resellers${qs({ id })}`, { method: "DELETE" })
  return { status: "ok" }
}

export type TelegramSettings = {
  botToken: string | null
  repeatMinutes: number
}

export type TelegramRouteRow = TelegramRoute & { chat_labels: string[]; website_domain: string }

export type TelegramDestinationInput = Omit<TelegramDestination, "id" | "reseller_name"> & { id?: number }

export async function getTelegramSettings(): Promise<TelegramSettings> {
  return api("/api/telegram/settings")
}

export async function getTelegramTemplates(): Promise<TelegramTemplates> {
  return api("/api/telegram/templates")
}

export async function listTelegramInbox(): Promise<TelegramInboxRow[]> {
  const page = await api<{ items: TelegramInboxRow[] }>("/api/telegram/inbox")
  return page.items ?? []
}

export async function deleteTelegramInbox(chatIds: string[]): Promise<Ok> {
  await api("/api/telegram/inbox/delete", { method: "POST", body: JSON.stringify({ chat_ids: chatIds }) })
  return { status: "ok" }
}

export async function clearTelegramInbox(): Promise<Ok> {
  await api("/api/telegram/inbox/delete", { method: "POST", body: JSON.stringify({ all: true }) })
  return { status: "ok" }
}

export async function listTelegramDestinations(query: {
  page: number
  pageSize: number
  query: string
  resellerId: number
  allChats?: boolean
}): Promise<PageResult<TelegramDestination>> {
  return api(`/api/telegram/destinations${qs(query)}`)
}

export async function saveTelegramDestination(input: TelegramDestinationInput): Promise<Ok> {
  await api("/api/telegram/destinations", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function deleteTelegramDestination(id: number): Promise<Ok> {
  await api(`/api/telegram/destinations${qs({ id })}`, { method: "DELETE" })
  return { status: "ok" }
}

export async function saveTelegramTemplates(input: TelegramTemplates): Promise<Ok> {
  await api("/api/telegram/templates", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function saveSpamRule(input: SpamRule): Promise<Ok> {
  await api("/api/spam-rule", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function listSpamReports(): Promise<SpamReport[]> {
  return api("/api/spam-reports")
}

export async function saveBotToken(token: string): Promise<Ok> {
  await api("/api/telegram/token", { method: "POST", body: JSON.stringify({ token }) })
  return { status: "ok" }
}

export async function saveRepeatMinutes(minutes: number): Promise<Ok> {
  await api("/api/telegram/repeat", { method: "POST", body: JSON.stringify({ minutes }) })
  return { status: "ok" }
}

export async function listTelegramRoutes(query: {
  page: number
  pageSize: number
  query: string
  event: string
  resellerId: number
}): Promise<PageResult<TelegramRouteRow>> {
  return api(`/api/telegram/routes${qs(query)}`)
}

export async function saveTelegramRoute(input: {
  website_id: number
  events: TelegramEvent[]
  destination_ids: number[]
}): Promise<Ok> {
  await api("/api/telegram/routes", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function listTelegramDeliveries(query: {
  page: number
  pageSize: number
  query: string
  event: string
  status: string
  resellerId: number
}): Promise<PageResult<TelegramDelivery>> {
  return api(`/api/telegram/deliveries${qs(query)}`)
}

export async function clearTelegramDeliveries(): Promise<Ok> {
  await api("/api/telegram/deliveries", { method: "DELETE" })
  return { status: "ok" }
}

export async function openToolAccess(input: {
  website_id: number
  username: string
  product_id: string
  client_ip?: string
}): Promise<{ allowed: boolean; error?: string; open_url?: string; tool?: string }> {
  return api("/api/access", { method: "POST", body: JSON.stringify(input) })
}

export async function changePassword(password: string): Promise<Ok> {
  if (password.length < 8) {
    throw new Error("Use at least 8 characters")
  }
  await api("/api/password", { method: "POST", body: JSON.stringify({ password }) })
  return { status: "ok" }
}

export async function getAhrefsBarOverview(days: string): Promise<AhrefsBarOverview> {
  return api(`/api/ahrefs-bar/overview${qs({ days })}`)
}

export async function listAhrefsBarCache(query: {
  kind: "url" | "keyword"
  q?: string
  country?: string
  cursor?: string
  limit?: number
}): Promise<AhrefsBarCacheList> {
  return api(`/api/ahrefs-bar/cache${qs(query)}`)
}

export async function deleteAhrefsBarCache(query: {
  kind: "url" | "keyword"
  key?: string
  hex?: string
  shard?: string
  country?: string
}): Promise<{ deleted: boolean }> {
  return api(`/api/ahrefs-bar/cache${qs(query)}`, { method: "DELETE" })
}

export async function listAhrefsBarAccounts(query: {
  page: number
  pageSize: number
  query: string
  status: string
  resellerId?: number
}): Promise<PageResult<AhrefsBarAccount>> {
  return api(`/api/ahrefs-bar/accounts${qs(query)}`)
}

export async function getAhrefsBarAccount(id: number): Promise<AhrefsBarAccount> {
  return api(`/api/ahrefs-bar/accounts/${id}`)
}

export async function saveAhrefsBarAccount(input: {
  id?: number
  reseller_id?: number
  name: string
  access_token_json?: string
  status: string
}): Promise<Ok> {
  await api("/api/ahrefs-bar/accounts", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function deleteAhrefsBarAccount(id: number): Promise<Ok> {
  await api(`/api/ahrefs-bar/accounts${qs({ id })}`, { method: "DELETE" })
  return { status: "ok" }
}

export async function ahrefsBarAccountLinkSources(accountId: number): Promise<AhrefsBarAccountLinkSources> {
  return api(`/api/ahrefs-bar/account-links/sources${qs({ accountId })}`)
}

export async function saveAhrefsBarAccountLink(
  followerAccountId: number,
  sourceAccountId: number,
): Promise<AhrefsBarAccountLinkCopy> {
  return api("/api/ahrefs-bar/account-links", {
    method: "POST",
    body: JSON.stringify({ follower_account_id: followerAccountId, source_account_id: sourceAccountId }),
  })
}

export async function deleteAhrefsBarAccountLink(followerAccountId: number): Promise<Ok> {
  await api(`/api/ahrefs-bar/account-links${qs({ follower: followerAccountId })}`, { method: "DELETE" })
  return { status: "ok" }
}

export async function listAhrefsBarPortals(query: {
  page: number
  pageSize: number
  query: string
  resellerId?: number
}): Promise<PageResult<AhrefsBarPortal>> {
  return api(`/api/ahrefs-bar/portals${qs(query)}`)
}

export async function getAhrefsBarPortal(id: number): Promise<AhrefsBarPortal> {
  return api(`/api/ahrefs-bar/portals/${id}`)
}

export async function saveAhrefsBarPortal(input: {
  id?: number
  reseller_id?: number
  name: string
  site_url: string
  cookie_name: string
  check_url?: string
  product_ids?: string
  shared_secret?: string
  enabled: boolean
}): Promise<Ok> {
  await api("/api/ahrefs-bar/portals", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function deleteAhrefsBarPortal(id: number): Promise<Ok> {
  await api(`/api/ahrefs-bar/portals${qs({ id })}`, { method: "DELETE" })
  return { status: "ok" }
}

export async function getAhrefsBarSettings(resellerId = 0): Promise<AhrefsBarSettings> {
  return api(`/api/ahrefs-bar/settings${qs({ resellerId: resellerId || undefined })}`)
}

export async function saveAhrefsBarSettings(input: {
  reseller_id?: number
  hourly_limit: number
  daily_limit: number
  cache_ttl_hours: number
  sticky_minutes: number
  refund_on_5xx: boolean
}): Promise<Ok> {
  await api("/api/ahrefs-bar/settings", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function listAhrefsBarCosts(): Promise<{ items: AhrefsBarEndpointCost[] }> {
  return api("/api/ahrefs-bar/costs")
}

export async function saveAhrefsBarCost(input: {
  endpoint: string
  credits: number
  class: string
}): Promise<Ok> {
  await api("/api/ahrefs-bar/costs", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function listAhrefsBarUserLimits(query: {
  page: number
  pageSize: number
  query: string
  resellerId?: number
}): Promise<PageResult<AhrefsBarUserLimit>> {
  return api(`/api/ahrefs-bar/user-limits${qs(query)}`)
}

export async function saveAhrefsBarUserLimit(input: {
  id?: number
  reseller_id?: number
  amember_login: string
  hourly_limit: number
  daily_limit: number
  expires_at?: string
}): Promise<Ok> {
  await api("/api/ahrefs-bar/user-limits", { method: "POST", body: JSON.stringify(input) })
  return { status: "ok" }
}

export async function deleteAhrefsBarUserLimit(id: number): Promise<Ok> {
  await api(`/api/ahrefs-bar/user-limits${qs({ id })}`, { method: "DELETE" })
  return { status: "ok" }
}

export async function listAhrefsBarUsage(query: {
  page: number
  pageSize: number
  query: string
  resellerId?: number
  view?: "users" | "events"
  login?: string
  accountId?: number
}): Promise<PageResult<AhrefsBarUsageRow>> {
  return api(`/api/ahrefs-bar/usage${qs(query)}`)
}

export async function listAhrefsBarSessions(query: {
  page: number
  pageSize: number
  query: string
  resellerId?: number
  accountId?: number
}): Promise<PageResult<AhrefsBarSession>> {
  return api(`/api/ahrefs-bar/sessions${qs(query)}`)
}

export async function assignAhrefsBarSessionSticky(input: {
  token: string
  account_id: number
  minutes?: number
  force?: boolean
}): Promise<{
  status: string
  sticky_account_id: number
  sticky_account_name?: string
  sticky_until?: string
  cleared?: boolean
  reactivated?: boolean
}> {
  return api("/api/ahrefs-bar/sessions/sticky", {
    method: "POST",
    body: JSON.stringify(input),
  })
}

export async function listAhrefsBarUsageUsers(query: {
  page: number
  pageSize: number
  query: string
  resellerId?: number
}): Promise<PageResult<AhrefsBarUsageUserRow>> {
  return api(`/api/ahrefs-bar/usage${qs({ ...query, view: "users" })}`)
}

export async function getAhrefsBarMeters(login: string, resellerId?: number): Promise<AhrefsBarMeters> {
  return api(`/api/ahrefs-bar/meters${qs({ login, resellerId: resellerId || undefined })}`)
}

export async function resetAhrefsBarMeters(login: string, resellerId?: number): Promise<AhrefsBarMeters> {
  return api(`/api/ahrefs-bar/meters/reset`, {
    method: "POST",
    body: JSON.stringify({ login, reseller_id: resellerId || 0 }),
  })
}

export type AhrefsBarExtInfo = {
  extension_dir: string
  extension_ok: boolean
  template_dir: string
  template_ok: boolean
  public_api: string
  reseller_id: number
  reseller_name?: string
  needs_reseller?: boolean
  portals: string[]
}

export async function getAhrefsBarExtInfo(resellerId = 0): Promise<AhrefsBarExtInfo> {
  return api(`/api/ahrefs-bar/extension-info${qs({ resellerId: resellerId || undefined })}`)
}

async function downloadAuthenticated(path: string, filename: string) {
  // Same base as api() — empty NEXT_PUBLIC_PANEL_API means same-origin /api (nginx → :18090).
  // Do NOT use || fallback to 127.0.0.1 (breaks prod downloads).
  const token = readSession()?.token
  const response = await fetch(`${API}${path}`, {
    credentials: "include",
    headers: token ? { Authorization: `Bearer ${token}` } : {},
  })
  if (!response.ok) {
    let message = "Download failed"
    try {
      const body = (await response.json()) as { error?: string }
      if (body.error) message = body.error
    } catch {
      /* ignore */
    }
    throw new Error(message)
  }
  const blob = await response.blob()
  const url = URL.createObjectURL(blob)
  const a = document.createElement("a")
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  a.remove()
  URL.revokeObjectURL(url)
}

export async function downloadAhrefsBarExtension(resellerId = 0): Promise<void> {
  await downloadAuthenticated(
    `/api/ahrefs-bar/extension.zip${qs({ resellerId: resellerId || undefined })}`,
    "ahrefs-bar-extension.zip",
  )
}

export async function downloadAhrefsBarTMCheck(): Promise<void> {
  await downloadAuthenticated("/api/ahrefs-bar/tm-check.php", "tm-check.php")
}

// --- Auto-Pool Tools ---
export type AccountPoolItem = {
  id: number
  website_id: number
  website_name: string
  website_domain: string
  tool_name: string
  email: string
  password: string
  /** 0 = no proxy, -1 = a proxy that is not in this operator's list */
  proxy_id: number
  proxy_label: string
  status: string
  has_cookie: boolean
  cookie_updated_at: string
  last_error: string
  last_used_at: string
  cooldown_until: string
  notes: string
  created_at: string
}

export type AccountPoolListResp = {
  items: AccountPoolItem[]
  counts: Record<string, number>
  page: number
  page_size: number
  total: number
}

/** owner is the reseller it belongs to; only the master gets it */
export type PoolProxyChoice = { id: number; label: string; owner: string }

export type AccountPoolOptionsResp = {
  websites: {
    id: number
    name: string
    domain: string
    tool_name: string
  }[]
  proxies: PoolProxyChoice[]
  resellers: { id: number; username: string }[]
  is_master: boolean
}

export type AccountPoolEvent = {
  id: number
  website_id: number
  website_name: string
  website_domain: string
  tool_name: string
  event_type: string
  from_email: string
  to_email: string
  reason: string
  created_at: string
}

export function listMyAutomation() {
  return api<{ items: MyAutomationTool[] }>("/api/my-automation")
}

export function listMyAutomationLogs(query: { page: number; pageSize: number; jobId?: number; level?: string }) {
  return api<PageResult<MyAutomationLog>>(`/api/my-automation/logs${qs(query)}`)
}

export function saveMyAutomationLogin(
  id: number,
  input: { username: string; password?: string; totp_key?: string; clear_totp?: boolean },
) {
  return api<Ok>(`/api/my-automation/${id}/login`, { method: "POST", body: JSON.stringify(input) })
}

export function runMyAutomation(id: number) {
  return api<Ok>(`/api/my-automation/${id}/run`, { method: "POST" })
}

export function getAccountPoolAccess() {
  return api<{ allowed: boolean }>("/api/account-pool/access")
}

export function getRecloudPoolAccess() {
  return api<{ allowed: boolean }>("/api/recloud-pool/access")
}

export function listPoolWebsites() {
  return api<{ items: { id: number; name: string; domain: string }[] }>(
    "/api/websites/options",
  )
}

export function getAccountPoolOptions() {
  return api<AccountPoolOptionsResp>("/api/account-pool/options")
}

export function listAccountPool(query: {
  website_id?: string
  reseller_id?: string
  tab?: string
  q?: string
  page?: number
  page_size?: number
}) {
  return api<AccountPoolListResp>(`/api/account-pool${qs(query)}`)
}

export function saveAccountPool(body: {
  id?: number
  website_id: number
  tool_name?: string
  email: string
  password: string
  proxy_id?: number
  notes?: string
}) {
  return api<{ id: number; ok: boolean }>("/api/account-pool", {
    method: "POST",
    body: JSON.stringify(body),
  })
}

export function bulkAddAccountPool(body: {
  website_id: number
  tool_name?: string
  proxy_id?: number
  lines: string
}) {
  return api<{ added: number; skipped: number }>("/api/account-pool/bulk", {
    method: "POST",
    body: JSON.stringify(body),
  })
}

export function setAccountPoolProxy(id: number, proxyId: number) {
  return api<{ ok: boolean }>(`/api/account-pool/${id}/proxy`, {
    method: "POST",
    body: JSON.stringify({ proxy_id: proxyId }),
  })
}

export function deleteAccountPool(id: number) {
  return api<{ ok: boolean }>(`/api/account-pool?id=${id}`, { method: "DELETE" })
}

export function testAccountPool(id: number) {
  return api<{
    ok: boolean
    status: string
    user_id?: number
    cookie_len?: number
    proxy_failed?: boolean
    message_code?: string
    message?: string
  }>(`/api/account-pool/${id}/test`, { method: "POST" })
}

export function switchAccountPool(body: {
  website_id: number
  tool_name: string
  mark_status?: string
  reason?: string
}) {
  return api<{ ok: boolean; account?: AccountPoolItem; error?: string }>(
    "/api/account-pool/switch",
    { method: "POST", body: JSON.stringify(body) },
  )
}

export function getAccountPoolAnalytics(query: {
  website_id?: string
  reseller_id?: string
  page?: number
  page_size?: number
}) {
  return api<{
    counts: Record<string, number>
    events: AccountPoolEvent[]
    page: number
    page_size: number
    total: number
  }>(`/api/account-pool/analytics${qs(query)}`)
}

export type RecloudPoolSlot = {
  id: number
  website_id: number
  website_name: string
  website_domain: string
  label: string
  upstream_url: string
  has_cookie: boolean
  cookie_len: number
  proxy: string
  automation_job_id: number
  pool_group?: string
  pool_source_id?: number
  pool_source_label?: string
  pooled_count?: number
  status: string
  last_error: string
  active_users: number
  cooldown_until?: string
  last_checked_at: string
  created_at: string
}

export type RecloudPoolAutoJob = {
  id: number
  name: string
  provider: string
  job_kind: string
  interval_minutes: number
  enabled: boolean
}

export function listRecloudPool(websiteId?: number | string) {
  const q = websiteId && websiteId !== "all" ? `?website_id=${websiteId}` : ""
  return api<{
    items: RecloudPoolSlot[]
    websites: { id: number; name: string; domain: string }[]
    automation_jobs?: RecloudPoolAutoJob[]
  }>(`/api/recloud-pool${q}`)
}

export function saveRecloudPoolSlot(payload: {
  id?: number
  website_id: number
  label: string
  upstream_url: string
  cookie?: string
  proxy?: string
  automation_job_id?: number
  pool_group?: string
  pool_source_id?: number
  status?: string
}) {
  return api<{ ok: boolean; id: number }>(`/api/recloud-pool`, {
    method: "POST",
    body: JSON.stringify(payload),
  })
}

export function deleteRecloudPoolSlot(id: number) {
  return api<{ ok: boolean }>(`/api/recloud-pool/${id}`, { method: "DELETE" })
}

export function fetchRecloudPoolSlotCookie(id: number) {
  return api<{ ok: boolean; cookie: string }>(`/api/recloud-pool/${id}/cookie`)
}

export function checkRecloudPoolSlots(payload: { slot_id?: number; website_id?: number }) {
  return api<{ ok: boolean; slot_id?: number; status?: string; last_error?: string; checked?: number; healthy?: number }>(
    `/api/recloud-pool/check`,
    {
      method: "POST",
      body: JSON.stringify(payload),
    },
  )
}

export function runRecloudPoolSlotAutomation(id: number) {
  return api<{ ok: boolean; slot_id: number; job_id: number; label: string }>(
    `/api/recloud-pool/${id}/run-automation`,
    { method: "POST" },
  )
}

export function runRecloudPoolAllAutomation(payload?: { website_id?: number; missing_only?: boolean }) {
  return api<{
    ok: boolean
    started: number
    jobs: { slot_id: number; job_id: number; label: string }[]
  }>(`/api/recloud-pool/run-automation`, {
    method: "POST",
    body: JSON.stringify(payload || {}),
  })
}

export type SemrushOfficialSlot = {
  id: number
  account_id?: number
  website_id: number
  website_name: string
  website_domain: string
  source_type: "account_pool" | "mapped_account" | "manual" | "rankytools"
  label: string
  semrush_uid?: string
  ranky_lb_id?: number
  has_cookie: boolean
  cookie_len: number
  proxy: string
  pool_source_id?: number
  show_limit?: boolean
  status: string
  last_error: string
  active_users: number
  last_checked_at: string
  created_at?: string
}

export function listSemrushOfficialPool(websiteId?: number | string) {
  const q = websiteId && websiteId !== "all" ? `?website_id=${websiteId}` : ""
  return api<{
    is_master: boolean
    auto_login_slots: number
    items: SemrushOfficialSlot[]
    websites: { id: number; name: string; domain: string }[]
    logs?: { time: string; website_id: number; level: string; message: string }[]
  }>(`/api/semrush-official-pool${q}`)
}

export function getSemrushOfficialConfig(websiteId: number) {
  return api<{ ok: boolean; website_id: number; auto_login_slots: number }>(
    `/api/semrush-official-pool/config?website_id=${websiteId}`,
  )
}

export function saveSemrushOfficialConfig(websiteId: number, autoLoginSlots: number) {
  return api<{ ok: boolean; website_id: number; auto_login_slots: number }>(
    `/api/semrush-official-pool/config`,
    {
      method: "POST",
      body: JSON.stringify({ website_id: websiteId, auto_login_slots: autoLoginSlots }),
    },
  )
}

export function saveSemrushOfficialSlot(payload: {
  id?: number
  website_id: number
  label: string
  cookie?: string
  proxy?: string
  pool_source_id?: number
  status?: string
}) {
  return api<{ ok: boolean; id: number }>(`/api/semrush-official-pool`, {
    method: "POST",
    body: JSON.stringify(payload),
  })
}

export function deleteSemrushOfficialSlot(id: number) {
  return api<{ ok: boolean }>(`/api/semrush-official-pool/${id}`, { method: "DELETE" })
}

export function fetchSemrushOfficialSlotCookie(id: number) {
  return api<{ ok: boolean; cookie: string }>(`/api/semrush-official-pool/${id}/cookie`)
}

export function toggleSemrushOfficialShowLimit(id: number, showLimit: boolean) {
  return api<{ ok: boolean; id: number; show_limit: boolean }>(`/api/semrush-official-pool/${id}/show-limit`, {
    method: "POST",
    body: JSON.stringify({ show_limit: showLimit }),
  })
}

export function syncRankyToolsOfficialPool(websiteId: number, sync = true) {
  return api<{ ok: boolean; added?: number; updated?: number; removed?: number; started?: boolean }>(
    `/api/semrush-official-pool/sync-ranky`,
    {
      method: "POST",
      body: JSON.stringify({ website_id: websiteId, sync }),
    },
  )
}



export type AhrefsCacheCounts = { cache: number; official: number; mixed: number; total: number }
export type AhrefsCacheStats = {
  days: number
  since: string
  daily: Array<AhrefsCacheCounts & { day: string }>
  totals: AhrefsCacheCounts
  cache_percent: number
  by_class: Array<AhrefsCacheCounts & { name: string }>
  by_endpoint: Array<AhrefsCacheCounts & { name: string }>
  event_websites: number[]
  cache_now: Record<string, unknown> | null
}

export async function getAhrefsCacheStats(query: { websiteId: number; days: string }): Promise<AhrefsCacheStats> {
  return api(`/api/ahrefs-cache/stats${qs(query)}`)
}

export type AhrefsCacheLogRow = {
  id: number
  ts: string
  username: string
  class: string
  source: string
  tag: string
  status: number
  endpoint: string
  target: string
}

export async function getAhrefsCacheLogs(query: {
  websiteId: number
  days: string
  username?: string
  source?: string
  q?: string
  page: number
  pageSize: number
}): Promise<PageResult<AhrefsCacheLogRow>> {
  return api(`/api/ahrefs-cache/logs${qs(query)}`)
}

export type AhrefsCacheLogUser = { username: string; total: number; cache: number; official: number; mixed: number; last: string }

export async function getAhrefsCacheLogUsers(query: {
  websiteId: number
  days: string
  username?: string
  page: number
  pageSize: number
}): Promise<PageResult<AhrefsCacheLogUser>> {
  return api(`/api/ahrefs-cache/logs${qs({ ...query, group: "user" })}`)
}

export async function getAhrefsCacheUsers(query: {
  websiteId: number
  days: string
  query: string
  page: number
  pageSize: number
}): Promise<PageResult<AhrefsCacheCounts & { name: string }>> {
  return api(`/api/ahrefs-cache/users${qs(query)}`)
}

export async function clearAhrefsCacheLogs(input: { website_id: number; username?: string }): Promise<{ cleared: number }> {
  return api("/api/ahrefs-cache/logs/clear", { method: "POST", body: JSON.stringify(input) })
}
