-- amzpremium.com cloud one-click sites: create one empty account row each (no cookie, no pool).
-- Panel login needs an account row to exist. Cookies are pasted later in the panel
-- (or pooled manually via Use-from-account). Recloud amzc* sites are not touched here.

SET SESSION sql_mode = 'NO_ENGINE_SUBSTITUTION';

INSERT INTO accounts (website_id, name, cookie, user_agent_id, user_agent, proxy_id, proxy, status, show_limit, description, automation_task_uid, automation_ingest_key, cookie_updated_at, last_used_at)
SELECT w.id,
       w.name,
       '',
       NULL,
       '',
       NULL,
       '',
       'active',
       0,
       '',
       '',
       '',
       '',
       ''
  FROM websites w
 WHERE w.domain LIKE '%.amzpremium.com'
   AND COALESCE(w.kind, '') != 'recloud'
   AND NOT EXISTS (SELECT 1 FROM accounts a WHERE a.website_id = w.id);
