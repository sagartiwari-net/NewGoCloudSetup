-- 5StarSeoTools Semrush fssm1/fssm2 — recloud websites, product id 5.

-- fssm1
INSERT INTO tools (name, category, limits_json)
SELECT '5StarSeoTools Semrush 1', 'recloud', '[]'
WHERE NOT EXISTS (SELECT 1 FROM tools WHERE name='5StarSeoTools Semrush 1');

INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, kind, upstream_url, access_slug)
SELECT t.id, '5StarSeoTools Semrush 1', 'fssm1.upays.in', REPLACE(UUID(),'-',''), 30, '{}', 1, 'recloud', 'https://sem1.5starseotools.com', 'fssm1'
FROM tools t
WHERE t.name='5StarSeoTools Semrush 1'
  AND NOT EXISTS (SELECT 1 FROM websites WHERE domain IN ('fssm1.upays.in','fssm1.gt4rents.com'))
LIMIT 1;

INSERT INTO accounts (website_id, name, cookie, user_agent_id, user_agent, proxy_id, proxy, status, show_limit, description, automation_task_uid, automation_ingest_key, cookie_updated_at, last_used_at)
SELECT w.id, w.name, '', NULL, '', NULL, '', 'active', 1, 'fssm1', '', '', UTC_TIMESTAMP(), ''
FROM websites w
WHERE w.domain='fssm1.upays.in'
  AND NOT EXISTS (SELECT 1 FROM accounts a WHERE a.website_id=w.id);

INSERT INTO products (website_id, product_name, product_ids_json)
SELECT w.id, w.name, '["5"]'
FROM websites w
WHERE w.domain='fssm1.upays.in'
  AND NOT EXISTS (SELECT 1 FROM products p WHERE p.website_id=w.id);

UPDATE products p
JOIN websites w ON w.id=p.website_id
SET p.product_ids_json='["5"]', p.product_name=w.name
WHERE w.domain='fssm1.upays.in';

UPDATE websites
SET name='5StarSeoTools Semrush 1', access_slug='fssm1', kind='recloud',
    upstream_url='https://sem1.5starseotools.com', session_security_enabled=1
WHERE domain='fssm1.upays.in';

-- fssm2
INSERT INTO tools (name, category, limits_json)
SELECT '5StarSeoTools Semrush 2', 'recloud', '[]'
WHERE NOT EXISTS (SELECT 1 FROM tools WHERE name='5StarSeoTools Semrush 2');

INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, kind, upstream_url, access_slug)
SELECT t.id, '5StarSeoTools Semrush 2', 'fssm2.upays.in', REPLACE(UUID(),'-',''), 30, '{}', 1, 'recloud', 'https://sem2.5starseotools.com', 'fssm2'
FROM tools t
WHERE t.name='5StarSeoTools Semrush 2'
  AND NOT EXISTS (SELECT 1 FROM websites WHERE domain IN ('fssm2.upays.in','fssm2.gt4rents.com'))
LIMIT 1;

INSERT INTO accounts (website_id, name, cookie, user_agent_id, user_agent, proxy_id, proxy, status, show_limit, description, automation_task_uid, automation_ingest_key, cookie_updated_at, last_used_at)
SELECT w.id, w.name, '', NULL, '', NULL, '', 'active', 1, 'fssm2', '', '', UTC_TIMESTAMP(), ''
FROM websites w
WHERE w.domain='fssm2.upays.in'
  AND NOT EXISTS (SELECT 1 FROM accounts a WHERE a.website_id=w.id);

INSERT INTO products (website_id, product_name, product_ids_json)
SELECT w.id, w.name, '["5"]'
FROM websites w
WHERE w.domain='fssm2.upays.in'
  AND NOT EXISTS (SELECT 1 FROM products p WHERE p.website_id=w.id);

UPDATE products p
JOIN websites w ON w.id=p.website_id
SET p.product_ids_json='["5"]', p.product_name=w.name
WHERE w.domain='fssm2.upays.in';

UPDATE websites
SET name='5StarSeoTools Semrush 2', access_slug='fssm2', kind='recloud',
    upstream_url='https://sem2.5starseotools.com', session_security_enabled=1
WHERE domain='fssm2.upays.in';

SELECT w.id, w.name, w.domain, w.access_slug, w.kind, w.upstream_url,
       a.id AS account_id, CHAR_LENGTH(TRIM(a.cookie)) AS cookie_len, p.product_ids_json
FROM websites w
LEFT JOIN accounts a ON a.website_id=w.id
LEFT JOIN products p ON p.website_id=w.id
WHERE w.domain IN ('fssm1.upays.in','fssm2.upays.in')
ORDER BY w.domain;
