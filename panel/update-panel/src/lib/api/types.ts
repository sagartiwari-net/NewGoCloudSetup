export type Role = "master" | "reseller"

export type Operator = {
  id: number
  username: string
  role: Role
  website_ids: number[]
  ahrefs_bar_enabled?: boolean
}

export type ToolLimitDef = {
  key: string
  label: string
  reset_days: number
}

export type Tool = {
  id: number
  name: string
  category: string
  limits: ToolLimitDef[]
}

export type Website = {
  id: number
  tool_id: number
  name: string
  domain: string
  secret_key: string
  session_duration: number
  default_limits: Record<string, number>
  session_security_enabled: boolean
  access_slug?: string
}

export type AccessSiteTool = {
  id: number
  name: string
  access_slug: string
}

export type AccessSite = {
  id: number
  domain: string
  enabled: boolean
  note: string
  created_at: string
  website_ids: number[]
  tools: AccessSiteTool[]
  key?: string
}

export type AccessReject = {
  id: number
  website_id: number
  website_name: string
  username: string
  client_ip: string
  reason: string
  message: string
  site_domain: string
  tool_slug: string
  created_at: string
}

export type RecloudTool = {
  website_id: number
  tool_name: string
  domain: string
  upstream_url: string
  account_id: number
  cookie_updated_at: string
}

export type RecloudToolDetail = RecloudTool & {
  cookie: string
}

export type AutomationProvider = {
  id: string
  label: string
}

export type AutomationCredential = {
  id: number
  name: string
  provider: string
  username: string
  has_password: boolean
  has_totp: boolean
  updated_at: string
}

export type AutomationJob = {
  id: number
  name: string
  provider: string
  credential_id: number
  credential_name: string
  target_website_id: number
  target_label: string
  target_account_id: number
  target_account_name: string
  job_kind: "tool" | "session"
  wake_website_ids: number[]
  interval_minutes: number
  enabled: boolean
  running?: boolean
  last_run_at: string
  last_result: "" | "ok" | "failed"
  last_reason: string
  next_run_at: string
}

export type AutomationStorageRow = {
  credential_id: number
  name: string
  provider: string
  updated_at: string
  job_count: number
}

export type AutomationStorageDetail = {
  credential_id: number
  provider: string
  cookie: string
  user_agent: string
  updated_at: string
}

export type AutomationLog = {
  id: number
  created_at: string
  job_id: number
  job_name: string
  credential_id: number
  credential_name: string
  level: "info" | "error"
  message: string
}

export type MyAutomationTool = {
  id: number
  tool: string
  account: string
  domain: string
  enabled: boolean
  running: boolean
  last_run_at: string
  last_result: "" | "ok" | "failed"
  last_reason: string
  can_edit: boolean
  lock_reason: string
  cookie_only: boolean
  username: string
  has_password: boolean
  has_totp: boolean
  needs_email: boolean
}

export type MyAutomationLog = {
  id: number
  created_at: string
  job_id: number
  tool: string
  account: string
  level: "info" | "error"
  message: string
}

export type AutomationWebsite = {
  id: number
  tool_id: number
  name: string
  domain: string
  kind: string
  accounts: Array<{ id: number; name: string }>
}

export type AutomationOptions = {
  providers: AutomationProvider[]
  credentials: Array<{ id: number; name: string; provider: string; username: string }>
  websites: AutomationWebsite[]
  jobs: Array<{ id: number; name: string }>
}

export type CookieLink = {
  follower_account_id: number
  source_account_id: number
  follower_label: string
  source_label: string
  created_at: string
}

export type CookieLinkSource = {
  id: number
  label: string
}

export type CookieLinkSources = {
  is_source: boolean
  current: { source_account_id: number; source_label: string } | null
  sources: CookieLinkSource[]
}

export type CookieLinkCopy = {
  status: string
  cookie: string
  user_agent: string
  user_agent_id: number | null
  copied_user_agent: boolean
  source_account_id: number
  source_label: string
}

export type UserAgentProfile = {
  id: number
  name: string
  user_agent: string
  created_at: string
}

export type ProxyEndpoint = {
  id: number
  name: string
  proxy_type: "SOCKS5" | "HTTP" | "HTTPS"
  endpoint: string
  status: "active" | "inactive"
  created_at: string
}

export type MappedAccount = {
  id: number
  website_id: number
  website_name: string
  name: string
  cookie: string
  user_agent_id: number | null
  user_agent: string
  proxy_id: number | null
  proxy: string
  /** Tools may set logged_out / cooldown on failover; saving a cookie revives to active. */
  status: "active" | "inactive" | "logged_out" | "blocked" | "cooldown"
  last_used_at: string
  failure_count: number
  show_limit: boolean
  description: string
  automation_task_uid: string
  automation_ingest_key: string
  cookie_updated_at: string
}

export type UserLimitMeter = {
  key: string
  label: string
  reset_days: number
  used: number
  limit: number
  is_custom: boolean
}

export type PanelUser = {
  id: number
  website_id: number
  website_name: string
  tool_name: string
  username: string
  status: "active" | "suspended"
  custom_limit_expire_at: string | null
  limit_visibility: "" | "show" | "hide"
  meters: UserLimitMeter[]
}

export type LiveSession = {
  id: number
  website_id: number
  website_name: string
  session_token: string
  username: string
  client_ip: string
  expires_at: string
  created_at: string
  assigned_account_id: number
  assigned_account_name: string
}

export type UsageEvent = {
  id: number
  website_id: number
  website_name: string
  tool_name: string
  username: string
  limit_key: string
  limit_label: string
  reset_days: number
  action: string
  target_path: string
  amount: number
  timestamp: string
}

export type LoginEvent = {
  id: number
  website_id: number
  domain: string
  username: string
  client_ip: string
  user_agent: string
  logged_in_at: string
}

export type LogoutEvent = {
  id: number
  website_id: number
  domain: string
  username: string
  account_name: string
  next_account_name: string
  reason: string
  client_ip: string
  created_at: string
}

export type SwitchEvent = {
  id: number
  website_id: number
  domain: string
  username: string
  from_account_name: string
  to_account_name: string
  reason: string
  switched_at: string
}

export type ExtensionEvent = {
  id: number
  website_id: number
  domain: string
  tool_name: string
  username: string
  tool_key: string
  source: string
  action: string
  target_path: string
  page_url: string
  asin: string
  marketplace: string
  query_text: string
  status_code: number
  client_ip: string
  user_agent: string
  created_at: string
}

export type ProductMap = {
  id: number
  website_id: number
  website_name: string
  product_ids: string[]
  product_name: string
}

export type Violation = {
  id: number
  website_id: number
  website_name: string
  username: string
  client_ip: string
  reason: string
  created_at: string
}

export type SecurityEvent = {
  id: number
  website_id: number
  website_name: string
  username: string
  client_ip: string
  event_type: string
  attempted_url: string
  details: string
  user_agent: string
  created_at: string
}

export type TelegramEvent = "logout" | "spam" | "switch" | "network"

export type TelegramDestination = {
  id: number
  reseller_id: number
  reseller_name: string
  label: string
  chat_id: string
  enabled: boolean
}

export type TelegramRoute = {
  id: number
  website_id: number
  website_name: string
  events: TelegramEvent[]
  destination_ids: number[]
}

export type TelegramDelivery = {
  id: number
  website_id?: number
  reseller_names: string[]
  website_name: string
  website_domain: string
  username: string
  event: TelegramEvent
  recipients: Array<{ label: string; chat_id: string }>
  status: "sent" | "skipped" | "failed"
  error_text?: string
  reason?: string
  created_at: string
}

export type TelegramInboxRow = {
  chat_id: string
  username: string
  display_name: string
  last_text: string
  updated_at: string
}

export type TelegramTemplates = {
  logout: string
  spam: string
  switch: string
  network: string
}

export type AccessAlerts = {
  same_tool_count: number
  same_tool_minutes: number
  multi_tool_count: number
  multi_tool_minutes: number
  repeat_minutes: number
  repeat_hours: number
  repeat_min_opens: number
}

export type SpamRule = {
  window_minutes: number
  max_opens: number
  max_distinct_ips: number
}

export type SpamReport = {
  id: number
  website_id: number
  username: string
  tool_name: string
  reason: string
  created_at: string
  chat_labels: string[]
}

export type HostReport = {
  id: number
  website_id: number
  website_name: string
  username: string
  client_ip: string
  ip_type: "residential" | "hosting" | "proxy" | "vpn"
  org: string
  location: string
  created_at: string
  blocked: boolean
}

export type BlockedIP = {
  id: number
  website_id: number
  website_name: string
  client_ip: string
  reason: string
  created_at: string
}

export type IngestLog = {
  id: number
  website_id: number
  account_id: number
  ingest_key: string
  account_name: string
  website_name: string
  status: "saved" | "failed"
  error_message: string
  bytes_saved: number
  client_ip: string
  created_at: string
}

export type DashboardStats = {
  active_sessions: number
  accounts_total: number
  credit_hits_today: number
  active_users_list: Array<{
    username: string
    website_id?: number
    website_name: string
    client_ip: string
    created_at: string
    expires_at: string
    assigned_account_name: string
  }>
  credit_hits_7d: Array<{ day: string; hits: number }>
  attention: {
    cookies: {
      count: number
      items: Array<{ id: number; name: string; website_name?: string; health: string }>
    }
    limits: {
      count: number
      items: Array<{ username: string; tool_name: string; used: number; limit: number }>
    }
    expiring: {
      count: number
      items: Array<{ username: string; tool_name: string; expires_on: string }>
    }
  }
}

export type AnalyticsSummary = {
  days: number
  counts: {
    logins: number
    unique_users: number
    extension: number
    switches: number
  }
  series: Array<{ day: string; logins: number; extension: number; switches: number }>
  top_users: Array<{ username: string; logins: number; extension: number; total: number }>
  top_actions: Array<{ name: string; count: number }>
  tools: Array<{ tool_key: string; tool_name: string; count: number }>
  switch_reasons: Array<{ name: string; count: number }>
}

export type UserReportWebsite = {
  id: number
  domain: string
  name: string
  tool_name: string
}

export type DirectoryUser = {
  username: string
  status: string
  website_count: number
  website_ids: number[]
  website_names: string[]
  tool_names: string[]
  primary_website_id: number
  login_count: number
  distinct_ips: number
  last_login_at: string
}

export type UserReportIP = {
  client_ip: string
  ip_type: string
  org: string
  location: string
  login_count: number
  last_seen_at: string
  domains: string
  blocked: boolean
}

export type UserReport = {
  user: PanelUser | null
  websites: UserReportWebsite[]
  meters: UserLimitMeter[]
  ips: UserReportIP[]
  summary: {
    login_count: number
    switch_count: number
    extension_count: number
    usage_hit_count: number
    last_login_at: string
    active_session: LiveSession | null
    distinct_ips: number
  }
}

export type UserReportSecurityRow = {
  kind: "violation" | "security"
  id: number
  website_id: number
  website_name: string
  username: string
  client_ip: string
  reason: string
  event_type: string
  attempted_url: string
  details: string
  user_agent: string
  created_at: string
}

export type IpReportUser = {
  username: string
  login_count: number
  last_login_at: string
  website_names: string[]
  website_ids: number[]
  source?: string
}

export type IpReport = {
  ip: string
  classification: {
    ip_type: string
    type_label: string
    org: string
    location: string
    classified_at: string
    blocked: boolean
    lookup: {
      country?: string
      region?: string
      city?: string
      isp?: string
      org?: string
      as?: string
      asname?: string
      proxy?: boolean
      hosting?: boolean
      mobile?: boolean
      type_label?: string
    }
  }
  summary: {
    login_count: number
    distinct_users: number
    user_count: number
    first_seen_at: string
    last_seen_at: string
  }
  users: IpReportUser[]
  recent_logins: Array<{
    id: number
    website_id: number
    domain: string
    website_name: string
    username: string
    user_agent: string
    logged_in_at: string
  }>
  host_reports: Array<{
    id: number
    website_id: number
    website_name: string
    username: string
    ip_type: string
    org: string
    location: string
    created_at: string
  }>
}

export type AhrefsBarFileCache = {
  enabled: boolean
  url_entries?: number
  kw_entries?: number
  url_bytes?: number
  kw_bytes?: number
  url_cap_gb?: number
  kw_cap_gb?: number
  ttl_hours?: number
  counts_ready?: boolean
}

export type AhrefsBarCacheEntry = {
  kind: string
  key: string
  display: string
  hex: string
  shard: string
  fetched_at: number
  last_used: number
  source: string
  approx_bytes: number
}

export type AhrefsBarCacheList = {
  enabled: boolean
  mode?: string
  items: AhrefsBarCacheEntry[]
  next_cursor?: string
  key?: string
  error?: string
}

export type AhrefsBarCounts = { total: number; cache: number; official: number; errors: number; credits: number }

export type AhrefsBarUsage = {
  days: number
  since: string
  until: string
  daily: Array<AhrefsBarCounts & { day: string }>
  totals: AhrefsBarCounts
  cache_percent: number | null
  history_from: string
}

export type AhrefsBarOverview = {
  accounts_total: number
  accounts_active: number
  accounts_bad: number
  portals_total: number
  live_sessions?: number
  usage?: AhrefsBarUsage
  file_cache?: AhrefsBarFileCache
}

export type AhrefsBarAccount = {
  id: number
  reseller_id: number
  reseller_username?: string
  name: string
  token_mask: string
  has_token: boolean
  status: string
  last_error: string
  cooldown_until: string
  last_used_at: string
  created_at: string
  updated_at: string
  access_token_json?: string
  source_account_id?: number
  source_label?: string
}

export type AhrefsBarAccountLinkSources = {
  is_source: boolean
  current: { source_account_id: number; source_label: string } | null
  sources: Array<{ id: number; label: string }>
}

export type AhrefsBarAccountLinkCopy = {
  status: string
  follower_account_id: number
  source_account_id: number
  source_label: string
  token_mask: string
}

export type AhrefsBarPortal = {
  id: number
  reseller_id: number
  reseller_username?: string
  name: string
  site_url: string
  cookie_name: string
  check_url: string
  product_ids: string
  has_secret: boolean
  secret_mask: string
  enabled: boolean
  created_at: string
  updated_at: string
  shared_secret?: string
}

export type AhrefsBarSettings = {
  reseller_id: number
  hourly_limit: number
  daily_limit: number
  cache_ttl_hours: number
  sticky_minutes: number
  refund_on_5xx: boolean
  updated_at: string
  exists: boolean
}

export type AhrefsBarEndpointCost = {
  endpoint: string
  credits: number
  class: string
}

export type AhrefsBarUserLimit = {
  id: number
  reseller_id: number
  amember_login: string
  hourly_limit: number
  daily_limit: number
  is_custom: boolean
  /** YYYY-MM-DD last valid IST day; empty = until manually deleted */
  expires_at?: string
  updated_at: string
}

export type AhrefsBarUsageRow = {
  id: number
  reseller_id: number
  amember_login: string
  account_id: number
  account_name?: string
  endpoint: string
  target: string
  credits: number
  cache_hit: boolean
  status_code: number
  created_at: string
  failover_attempt?: boolean
}

export type AhrefsBarSession = {
  token: string
  token_mask: string
  reseller_id: number
  reseller_username?: string
  amember_login: string
  email: string
  name: string
  portal_url: string
  expires_at: string
  last_seen: string
  created_at: string
  sticky_account_id: number
  sticky_until: string
  sticky_live: boolean
  sticky_account_name: string
  sticky_account_status: string
  sticky_account_error: string
}

export type AhrefsBarUsageUserRow = {
  amember_login: string
  reseller_id?: number
  requests: number
  credits: number
  cache_hits: number
  last_at: string
  hourly_used: number
  hourly_limit: number
  daily_used: number
  daily_limit: number
}

export type AhrefsBarMeters = {
  amember_login: string
  reseller_id: number
  hourly_used: number
  hourly_limit: number
  daily_used: number
  daily_limit: number
  hourly_remaining?: number
  daily_remaining?: number
  status?: string
}
