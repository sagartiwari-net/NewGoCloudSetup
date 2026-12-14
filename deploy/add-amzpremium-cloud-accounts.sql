-- amzpremium.com cloud one-click sites: create one account row each and cookie-share
-- from the matching *.upays.in owner (so hhlm.amzpremium.com uses hhlm.upays.in cookie).
-- Recloud amzc* sites are not touched here.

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

-- Follow the matching *.upays.in cookie for cloud tools — EXCEPT Helium 10.
-- hhlm.amzpremium.com is a separate website with its own mapped cookie (do not link).
DELETE acl FROM account_cookie_links acl
 JOIN accounts follower ON follower.id = acl.follower_account_id
 JOIN websites fw ON fw.id = follower.website_id
 WHERE fw.domain LIKE '%.amzpremium.com'
   AND COALESCE(fw.kind, '') != 'recloud'
   AND fw.domain != 'hhlm.amzpremium.com';

-- Drop any accidental Helium cookie-share link so amzpremium stays independent.
DELETE acl FROM account_cookie_links acl
 JOIN accounts follower ON follower.id = acl.follower_account_id
 JOIN websites fw ON fw.id = follower.website_id
 WHERE fw.domain = 'hhlm.amzpremium.com';

INSERT INTO account_cookie_links (follower_account_id, source_account_id, created_at)
SELECT follower.id, source.id, UTC_TIMESTAMP()
  FROM websites fw
  JOIN accounts follower ON follower.website_id = fw.id
  JOIN websites ow ON ow.domain = CONCAT(SUBSTRING_INDEX(fw.domain, '.', 1), '.upays.in')
  JOIN accounts source ON source.website_id = ow.id
 WHERE fw.domain LIKE '%.amzpremium.com'
   AND fw.domain != 'hhlm.amzpremium.com'
   AND COALESCE(fw.kind, '') != 'recloud'
   AND TRIM(COALESCE(source.cookie, '')) <> ''
   AND follower.id = (
        SELECT MIN(a2.id) FROM accounts a2 WHERE a2.website_id = fw.id
   )
   AND source.id = (
        SELECT MIN(a3.id) FROM accounts a3
         WHERE a3.website_id = ow.id AND TRIM(COALESCE(a3.cookie, '')) <> ''
   );

-- Proxies read accounts.cookie directly (links are a panel convenience).
UPDATE accounts follower
  JOIN account_cookie_links acl ON acl.follower_account_id = follower.id
  JOIN accounts source ON source.id = acl.source_account_id
  JOIN websites fw ON fw.id = follower.website_id
   SET follower.cookie = source.cookie,
       follower.status = 'active',
       follower.failure_count = 0,
       follower.cookie_updated_at = UTC_TIMESTAMP()
 WHERE fw.domain LIKE '%.amzpremium.com'
   AND fw.domain != 'hhlm.amzpremium.com'
   AND COALESCE(fw.kind, '') != 'recloud'
   AND TRIM(COALESCE(source.cookie, '')) <> '';
