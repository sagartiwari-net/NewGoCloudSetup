-- Restore hhlm.upays.in HELIUM mapped account from hhlm.amzpremium.com cookie,
-- then keep amzpremium following upays.
SET SESSION sql_mode = 'NO_ENGINE_SUBSTITUTION';

INSERT INTO accounts (website_id, name, cookie, user_agent_id, user_agent, proxy_id, proxy, status, show_limit, description, automation_task_uid, automation_ingest_key, cookie_updated_at, last_used_at)
SELECT ow.id,
       'HELIUM',
       src.cookie,
       src.user_agent_id,
       COALESCE(src.user_agent, ''),
       src.proxy_id,
       COALESCE(src.proxy, ''),
       'active',
       0,
       '',
       '',
       '',
       UTC_TIMESTAMP(),
       ''
  FROM websites ow
  JOIN websites fw ON fw.domain = 'hhlm.amzpremium.com'
  JOIN accounts src ON src.website_id = fw.id
 WHERE ow.domain = 'hhlm.upays.in'
   AND TRIM(COALESCE(src.cookie, '')) <> ''
   AND src.id = (
        SELECT MIN(a.id) FROM accounts a
         WHERE a.website_id = fw.id AND TRIM(COALESCE(a.cookie,'')) <> ''
   )
   AND NOT EXISTS (
        SELECT 1 FROM accounts a
         WHERE a.website_id = ow.id AND TRIM(COALESCE(a.cookie,'')) <> ''
   );

UPDATE accounts upays
  JOIN websites ow ON ow.id = upays.website_id AND ow.domain = 'hhlm.upays.in'
  JOIN websites fw ON fw.domain = 'hhlm.amzpremium.com'
  JOIN accounts src ON src.website_id = fw.id
   SET upays.cookie = src.cookie,
       upays.proxy_id = src.proxy_id,
       upays.proxy = src.proxy,
       upays.user_agent_id = src.user_agent_id,
       upays.user_agent = src.user_agent,
       upays.status = 'active',
       upays.failure_count = 0,
       upays.cookie_updated_at = UTC_TIMESTAMP()
 WHERE TRIM(COALESCE(src.cookie, '')) <> ''
   AND src.id = (
        SELECT MIN(a.id) FROM accounts a
         WHERE a.website_id = fw.id AND TRIM(COALESCE(a.cookie,'')) <> ''
   )
   AND upays.id = (
        SELECT MIN(a2.id) FROM accounts a2 WHERE a2.website_id = ow.id
   );

DELETE acl FROM account_cookie_links acl
 JOIN accounts follower ON follower.id = acl.follower_account_id
 JOIN websites fw ON fw.id = follower.website_id
 WHERE fw.domain = 'hhlm.amzpremium.com';

INSERT INTO account_cookie_links (follower_account_id, source_account_id, created_at)
SELECT follower.id, source.id, UTC_TIMESTAMP()
  FROM websites fw
  JOIN accounts follower ON follower.website_id = fw.id
  JOIN websites ow ON ow.domain = 'hhlm.upays.in'
  JOIN accounts source ON source.website_id = ow.id
 WHERE fw.domain = 'hhlm.amzpremium.com'
   AND TRIM(COALESCE(source.cookie, '')) <> ''
   AND follower.id = (SELECT MIN(a2.id) FROM accounts a2 WHERE a2.website_id = fw.id)
   AND source.id = (
        SELECT MIN(a3.id) FROM accounts a3
         WHERE a3.website_id = ow.id AND TRIM(COALESCE(a3.cookie, '')) <> ''
   );

UPDATE accounts follower
  JOIN account_cookie_links acl ON acl.follower_account_id = follower.id
  JOIN accounts source ON source.id = acl.source_account_id
  JOIN websites fw ON fw.id = follower.website_id
   SET follower.cookie = source.cookie,
       follower.proxy_id = source.proxy_id,
       follower.proxy = source.proxy,
       follower.status = 'active',
       follower.failure_count = 0,
       follower.cookie_updated_at = UTC_TIMESTAMP()
 WHERE fw.domain = 'hhlm.amzpremium.com'
   AND TRIM(COALESCE(source.cookie, '')) <> '';

SELECT w.domain, a.id, a.name, a.status,
       LENGTH(TRIM(COALESCE(a.cookie,''))) AS cookie_len,
       CASE WHEN TRIM(COALESCE(a.proxy,'')) <> '' OR a.proxy_id IS NOT NULL THEN 1 ELSE 0 END AS has_proxy
  FROM websites w
  JOIN accounts a ON a.website_id = w.id
 WHERE w.domain IN ('hhlm.upays.in', 'hhlm.amzpremium.com')
 ORDER BY w.domain, a.id;
