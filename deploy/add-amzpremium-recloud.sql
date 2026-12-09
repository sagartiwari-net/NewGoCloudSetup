-- amzpremium.com: 8 Amztoolsconsultant recloud mirrors on the same Go ports as *.upays.in.
-- Does NOT touch upays.in rows. Does NOT create a new reseller (managed via master / existing operator).
-- Creates 1 account per *.amzpremium.com recloud site and links it via account_cookie_links
-- to the matching amzc*.upays.in account so "Use from account" appears and cookies auto-sync.

SET SESSION sql_mode = 'NO_ENGINE_SUBSTITUTION';

INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, kind, upstream_url, access_slug)
SELECT src.tool_id,
       v.name,
       v.domain,
       CONCAT('secret_', REPLACE(v.domain, '.', '_')),
       COALESCE(src.session_duration, 30),
       COALESCE(NULLIF(TRIM(src.default_limits_json), ''), '{}'),
       1,
       'recloud',
       COALESCE(src.upstream_url, ''),
       v.slug
  FROM (
        SELECT 'amzckeepa.upays.in' owner, 'AmzPremium Keepa' name, 'amzckeepa.amzpremium.com' domain, 'ampamzckeepa' slug
        UNION ALL SELECT 'amzcheliumdia.upays.in', 'AmzPremium Helium10 Diamond', 'amzcheliumdia.amzpremium.com', 'ampamzcheliumdia'
        UNION ALL SELECT 'amzcheliumplat.upays.in', 'AmzPremium Helium10 Platinum', 'amzcheliumplat.amzpremium.com', 'ampamzcheliumplat'
        UNION ALL SELECT 'amzcselleramp.upays.in', 'AmzPremium SellerAmp', 'amzcselleramp.amzpremium.com', 'ampamzcselleramp'
        UNION ALL SELECT 'amzccg.upays.in', 'AmzPremium ChatGPT', 'amzccg.amzpremium.com', 'ampamzccg'
        UNION ALL SELECT 'amzcft.upays.in', 'AmzPremium Freedom Ticket', 'amzcft.amzpremium.com', 'ampamzcft'
        UNION ALL SELECT 'amzcnichs.upays.in', 'AmzPremium Niche Scraper', 'amzcnichs.amzpremium.com', 'ampamzcnichs'
        UNION ALL SELECT 'amzcenv.upays.in', 'AmzPremium Envato', 'amzcenv.amzpremium.com', 'ampamzcenv'
       ) v
  JOIN websites src ON src.domain = v.owner
 WHERE NOT EXISTS (SELECT 1 FROM websites x WHERE x.domain = v.domain)
   AND NOT EXISTS (SELECT 1 FROM websites x WHERE x.access_slug = v.slug);

-- Fix name if already seeded as "AmzPremium ChatGPT (Recloud)"
UPDATE websites
   SET name = 'AmzPremium ChatGPT'
 WHERE domain = 'amzccg.amzpremium.com'
   AND name = 'AmzPremium ChatGPT (Recloud)';

UPDATE products p
  JOIN websites w ON w.id = p.website_id
   SET p.product_name = 'AmzPremium ChatGPT'
 WHERE w.domain = 'amzccg.amzpremium.com'
   AND p.product_name = 'AmzPremium ChatGPT (Recloud)';

INSERT INTO products (website_id, product_name, product_ids_json)
SELECT w.id, w.name, '["amzpremium"]'
  FROM websites w
 WHERE w.domain LIKE '%.amzpremium.com'
   AND NOT EXISTS (SELECT 1 FROM products p WHERE p.website_id = w.id);

-- Create 1 account row per *.amzpremium.com recloud site (needed for "Use from account" UI)
-- and copy the current cookie from the matching amzc*.upays.in account.
INSERT INTO accounts (website_id, name, cookie, user_agent_id, user_agent, proxy_id, proxy, status, show_limit, description, automation_task_uid, automation_ingest_key, cookie_updated_at, last_used_at)
SELECT dst.id,
       dst.name,
       COALESCE(src_acc.cookie, ''),
       NULL,
       COALESCE(src_acc.user_agent, ''),
       NULL,
       '',
       'active',
       0,
       '',
       '',
       '',
       COALESCE(src_acc.cookie_updated_at, ''),
       ''
  FROM websites dst
  JOIN websites src ON src.domain = REPLACE(dst.domain, '.amzpremium.com', '.upays.in')
  LEFT JOIN accounts src_acc ON src_acc.id = (
       SELECT a2.id FROM accounts a2 WHERE a2.website_id = src.id ORDER BY a2.id ASC LIMIT 1
  )
 WHERE dst.domain LIKE 'amzc%.amzpremium.com'
   AND dst.kind = 'recloud'
   AND NOT EXISTS (SELECT 1 FROM accounts a WHERE a.website_id = dst.id);

-- Link each *.amzpremium.com account to its matching amzc*.upays.in account (cookie pool).
INSERT IGNORE INTO account_cookie_links (follower_account_id, source_account_id, created_at)
SELECT dst_acc.id,
       src_acc.id,
       DATE_FORMAT(UTC_TIMESTAMP(), '%Y-%m-%dT%H:%i:%sZ')
  FROM websites dst
  JOIN websites src ON src.domain = REPLACE(dst.domain, '.amzpremium.com', '.upays.in')
  JOIN accounts dst_acc ON dst_acc.id = (
       SELECT a1.id FROM accounts a1 WHERE a1.website_id = dst.id ORDER BY a1.id ASC LIMIT 1
  )
  JOIN accounts src_acc ON src_acc.id = (
       SELECT a2.id FROM accounts a2 WHERE a2.website_id = src.id ORDER BY a2.id ASC LIMIT 1
  )
 WHERE dst.domain LIKE 'amzc%.amzpremium.com'
   AND dst.kind = 'recloud';
