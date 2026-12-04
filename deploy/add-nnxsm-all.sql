-- Clean test hosts nnxsm1-5 — copy cookies from matching nxsmN.
-- Ports: nnxsm1=6319 nnxsm2=6318 nnxsm3=6320 nnxsm4=6321 nnxsm5=6322

-- nnxsm1
INSERT INTO tools (name, category, limits_json)
SELECT 'NoxTools Semrush 1 Test', 'recloud', '[]'
WHERE NOT EXISTS (SELECT 1 FROM tools WHERE name='NoxTools Semrush 1 Test');

INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, kind, upstream_url, access_slug)
SELECT t.id, 'NoxTools Semrush 1 Test', 'nnxsm1.upays.in', REPLACE(UUID(),'-',''), 30, '{}', 1, 'recloud', 'https://1.semrush.com.in', 'nnxsm1'
FROM tools t
WHERE t.name='NoxTools Semrush 1 Test'
  AND NOT EXISTS (SELECT 1 FROM websites WHERE domain IN ('nnxsm1.upays.in','nnxsm1.gt4rents.com'))
LIMIT 1;

INSERT INTO accounts (website_id, name, cookie, user_agent_id, user_agent, proxy_id, proxy, status, show_limit, description, automation_task_uid, automation_ingest_key, cookie_updated_at, last_used_at)
SELECT w.id, w.name, '', NULL, '', NULL, '', 'active', 1, 'nnxsm1 test', '', '', UTC_TIMESTAMP(), ''
FROM websites w
WHERE w.domain='nnxsm1.upays.in'
  AND NOT EXISTS (SELECT 1 FROM accounts a WHERE a.website_id=w.id);

UPDATE accounts dst
JOIN websites dw ON dw.id = dst.website_id AND dw.domain='nnxsm1.upays.in'
JOIN (
  SELECT src.cookie FROM accounts src
  JOIN websites sw ON sw.id = src.website_id AND sw.domain='nxsm1.upays.in'
  WHERE src.status='active' AND TRIM(src.cookie) <> ''
  ORDER BY src.id ASC LIMIT 1
) src
SET dst.cookie = src.cookie, dst.status = 'active', dst.cookie_updated_at = UTC_TIMESTAMP(), dst.name = 'NoxTools Semrush 1 Test';

INSERT INTO products (website_id, product_name, product_ids_json)
SELECT w.id, w.name, '["5"]' FROM websites w
WHERE w.domain='nnxsm1.upays.in' AND NOT EXISTS (SELECT 1 FROM products p WHERE p.website_id=w.id);

UPDATE products p JOIN websites w ON w.id=p.website_id
SET p.product_ids_json='["5"]', p.product_name=w.name WHERE w.domain='nnxsm1.upays.in';

-- nnxsm2
INSERT INTO tools (name, category, limits_json)
SELECT 'NoxTools Semrush 2 Test', 'recloud', '[]'
WHERE NOT EXISTS (SELECT 1 FROM tools WHERE name='NoxTools Semrush 2 Test');

INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, kind, upstream_url, access_slug)
SELECT t.id, 'NoxTools Semrush 2 Test', 'nnxsm2.upays.in', REPLACE(UUID(),'-',''), 30, '{}', 1, 'recloud', 'https://2.semrush.com.in', 'nnxsm2'
FROM tools t
WHERE t.name='NoxTools Semrush 2 Test'
  AND NOT EXISTS (SELECT 1 FROM websites WHERE domain IN ('nnxsm2.upays.in','nnxsm2.gt4rents.com'))
LIMIT 1;

INSERT INTO accounts (website_id, name, cookie, user_agent_id, user_agent, proxy_id, proxy, status, show_limit, description, automation_task_uid, automation_ingest_key, cookie_updated_at, last_used_at)
SELECT w.id, w.name, '', NULL, '', NULL, '', 'active', 1, 'nnxsm2 test', '', '', UTC_TIMESTAMP(), ''
FROM websites w
WHERE w.domain='nnxsm2.upays.in'
  AND NOT EXISTS (SELECT 1 FROM accounts a WHERE a.website_id=w.id);

UPDATE accounts dst
JOIN websites dw ON dw.id = dst.website_id AND dw.domain='nnxsm2.upays.in'
JOIN (
  SELECT src.cookie FROM accounts src
  JOIN websites sw ON sw.id = src.website_id AND sw.domain='nxsm2.upays.in'
  WHERE src.status='active' AND TRIM(src.cookie) <> ''
  ORDER BY src.id ASC LIMIT 1
) src
SET dst.cookie = src.cookie, dst.status = 'active', dst.cookie_updated_at = UTC_TIMESTAMP(), dst.name = 'NoxTools Semrush 2 Test';

INSERT INTO products (website_id, product_name, product_ids_json)
SELECT w.id, w.name, '["5"]' FROM websites w
WHERE w.domain='nnxsm2.upays.in' AND NOT EXISTS (SELECT 1 FROM products p WHERE p.website_id=w.id);

UPDATE products p JOIN websites w ON w.id=p.website_id
SET p.product_ids_json='["5"]', p.product_name=w.name WHERE w.domain='nnxsm2.upays.in';

-- nnxsm3
INSERT INTO tools (name, category, limits_json)
SELECT 'NoxTools Semrush 3 Test', 'recloud', '[]'
WHERE NOT EXISTS (SELECT 1 FROM tools WHERE name='NoxTools Semrush 3 Test');

INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, kind, upstream_url, access_slug)
SELECT t.id, 'NoxTools Semrush 3 Test', 'nnxsm3.upays.in', REPLACE(UUID(),'-',''), 30, '{}', 1, 'recloud', 'https://3.semrush.com.in', 'nnxsm3'
FROM tools t
WHERE t.name='NoxTools Semrush 3 Test'
  AND NOT EXISTS (SELECT 1 FROM websites WHERE domain IN ('nnxsm3.upays.in','nnxsm3.gt4rents.com'))
LIMIT 1;

INSERT INTO accounts (website_id, name, cookie, user_agent_id, user_agent, proxy_id, proxy, status, show_limit, description, automation_task_uid, automation_ingest_key, cookie_updated_at, last_used_at)
SELECT w.id, w.name, '', NULL, '', NULL, '', 'active', 1, 'nnxsm3 test', '', '', UTC_TIMESTAMP(), ''
FROM websites w
WHERE w.domain='nnxsm3.upays.in'
  AND NOT EXISTS (SELECT 1 FROM accounts a WHERE a.website_id=w.id);

UPDATE accounts dst
JOIN websites dw ON dw.id = dst.website_id AND dw.domain='nnxsm3.upays.in'
JOIN (
  SELECT src.cookie FROM accounts src
  JOIN websites sw ON sw.id = src.website_id AND sw.domain='nxsm3.upays.in'
  WHERE src.status='active' AND TRIM(src.cookie) <> ''
  ORDER BY src.id ASC LIMIT 1
) src
SET dst.cookie = src.cookie, dst.status = 'active', dst.cookie_updated_at = UTC_TIMESTAMP(), dst.name = 'NoxTools Semrush 3 Test';

INSERT INTO products (website_id, product_name, product_ids_json)
SELECT w.id, w.name, '["5"]' FROM websites w
WHERE w.domain='nnxsm3.upays.in' AND NOT EXISTS (SELECT 1 FROM products p WHERE p.website_id=w.id);

UPDATE products p JOIN websites w ON w.id=p.website_id
SET p.product_ids_json='["5"]', p.product_name=w.name WHERE w.domain='nnxsm3.upays.in';

-- nnxsm4
INSERT INTO tools (name, category, limits_json)
SELECT 'NoxTools Semrush 4 Test', 'recloud', '[]'
WHERE NOT EXISTS (SELECT 1 FROM tools WHERE name='NoxTools Semrush 4 Test');

INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, kind, upstream_url, access_slug)
SELECT t.id, 'NoxTools Semrush 4 Test', 'nnxsm4.upays.in', REPLACE(UUID(),'-',''), 30, '{}', 1, 'recloud', 'https://4.semrush.com.in', 'nnxsm4'
FROM tools t
WHERE t.name='NoxTools Semrush 4 Test'
  AND NOT EXISTS (SELECT 1 FROM websites WHERE domain IN ('nnxsm4.upays.in','nnxsm4.gt4rents.com'))
LIMIT 1;

INSERT INTO accounts (website_id, name, cookie, user_agent_id, user_agent, proxy_id, proxy, status, show_limit, description, automation_task_uid, automation_ingest_key, cookie_updated_at, last_used_at)
SELECT w.id, w.name, '', NULL, '', NULL, '', 'active', 1, 'nnxsm4 test', '', '', UTC_TIMESTAMP(), ''
FROM websites w
WHERE w.domain='nnxsm4.upays.in'
  AND NOT EXISTS (SELECT 1 FROM accounts a WHERE a.website_id=w.id);

UPDATE accounts dst
JOIN websites dw ON dw.id = dst.website_id AND dw.domain='nnxsm4.upays.in'
JOIN (
  SELECT src.cookie FROM accounts src
  JOIN websites sw ON sw.id = src.website_id AND sw.domain='nxsm4.upays.in'
  WHERE src.status='active' AND TRIM(src.cookie) <> ''
  ORDER BY src.id ASC LIMIT 1
) src
SET dst.cookie = src.cookie, dst.status = 'active', dst.cookie_updated_at = UTC_TIMESTAMP(), dst.name = 'NoxTools Semrush 4 Test';

INSERT INTO products (website_id, product_name, product_ids_json)
SELECT w.id, w.name, '["5"]' FROM websites w
WHERE w.domain='nnxsm4.upays.in' AND NOT EXISTS (SELECT 1 FROM products p WHERE p.website_id=w.id);

UPDATE products p JOIN websites w ON w.id=p.website_id
SET p.product_ids_json='["5"]', p.product_name=w.name WHERE w.domain='nnxsm4.upays.in';

-- nnxsm5
INSERT INTO tools (name, category, limits_json)
SELECT 'NoxTools Semrush 5 Test', 'recloud', '[]'
WHERE NOT EXISTS (SELECT 1 FROM tools WHERE name='NoxTools Semrush 5 Test');

INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, kind, upstream_url, access_slug)
SELECT t.id, 'NoxTools Semrush 5 Test', 'nnxsm5.upays.in', REPLACE(UUID(),'-',''), 30, '{}', 1, 'recloud', 'https://5.semrush.com.in', 'nnxsm5'
FROM tools t
WHERE t.name='NoxTools Semrush 5 Test'
  AND NOT EXISTS (SELECT 1 FROM websites WHERE domain IN ('nnxsm5.upays.in','nnxsm5.gt4rents.com'))
LIMIT 1;

INSERT INTO accounts (website_id, name, cookie, user_agent_id, user_agent, proxy_id, proxy, status, show_limit, description, automation_task_uid, automation_ingest_key, cookie_updated_at, last_used_at)
SELECT w.id, w.name, '', NULL, '', NULL, '', 'active', 1, 'nnxsm5 test', '', '', UTC_TIMESTAMP(), ''
FROM websites w
WHERE w.domain='nnxsm5.upays.in'
  AND NOT EXISTS (SELECT 1 FROM accounts a WHERE a.website_id=w.id);

UPDATE accounts dst
JOIN websites dw ON dw.id = dst.website_id AND dw.domain='nnxsm5.upays.in'
JOIN (
  SELECT src.cookie FROM accounts src
  JOIN websites sw ON sw.id = src.website_id AND sw.domain='nxsm5.upays.in'
  WHERE src.status='active' AND TRIM(src.cookie) <> ''
  ORDER BY src.id ASC LIMIT 1
) src
SET dst.cookie = src.cookie, dst.status = 'active', dst.cookie_updated_at = UTC_TIMESTAMP(), dst.name = 'NoxTools Semrush 5 Test';

INSERT INTO products (website_id, product_name, product_ids_json)
SELECT w.id, w.name, '["5"]' FROM websites w
WHERE w.domain='nnxsm5.upays.in' AND NOT EXISTS (SELECT 1 FROM products p WHERE p.website_id=w.id);

UPDATE products p JOIN websites w ON w.id=p.website_id
SET p.product_ids_json='["5"]', p.product_name=w.name WHERE w.domain='nnxsm5.upays.in';

SELECT w.domain, w.access_slug, w.upstream_url, a.id AS account_id,
       CHAR_LENGTH(TRIM(a.cookie)) AS cookie_len, p.product_ids_json
FROM websites w
LEFT JOIN accounts a ON a.website_id=w.id
LEFT JOIN products p ON p.website_id=w.id
WHERE w.domain IN (
  'nnxsm1.upays.in','nnxsm2.upays.in','nnxsm3.upays.in','nnxsm4.upays.in','nnxsm5.upays.in'
)
ORDER BY w.domain;
