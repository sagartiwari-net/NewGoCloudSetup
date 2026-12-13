-- Tanveer / PrideSeoTools Semrush Pro (auto_pool) on smrspro.prideseotools.com → :5341
-- Shares gt4-smrspro (semrush-pro-proxy). Cookie + email via Account Pool.
-- NO RankyTools sync — leave official-pool Ranky unused for this website.
-- Access slug: pdsmrspro. Product id ["5"].
-- Limits: daily credits + per-minute (1 day + 1 min).

SET SESSION sql_mode = 'NO_ENGINE_SUBSTITUTION';

INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, kind, upstream_url, access_slug)
SELECT t.id,
       'Tanveer Semrush Pro',
       'smrspro.prideseotools.com',
       'secret_smrspro_prideseotools_com',
       COALESCE(src.session_duration, 30),
       COALESCE(
         NULLIF(TRIM(src.default_limits_json), ''),
         '{"credits":50,"per_min_limit":10}'
       ),
       1,
       'auto_pool',
       '',
       'pdsmrspro'
  FROM tools t
  LEFT JOIN websites src ON src.domain = 'smrspro.upays.in'
 WHERE t.name = 'Semrush'
   AND NOT EXISTS (SELECT 1 FROM websites x WHERE x.domain = 'smrspro.prideseotools.com')
   AND NOT EXISTS (SELECT 1 FROM websites x WHERE x.access_slug = 'pdsmrspro');

UPDATE websites
   SET access_slug = 'pdsmrspro',
       name = 'Tanveer Semrush Pro',
       kind = 'auto_pool',
       default_limits_json = CASE
         WHEN TRIM(COALESCE(default_limits_json, '')) = '' OR default_limits_json = '{}'
           THEN COALESCE(
             (SELECT NULLIF(TRIM(src.default_limits_json), '') FROM websites src WHERE src.domain = 'smrspro.upays.in' LIMIT 1),
             '{"credits":50,"per_min_limit":10}'
           )
         ELSE default_limits_json
       END
 WHERE domain = 'smrspro.prideseotools.com'
   AND NOT EXISTS (
     SELECT 1 FROM websites x
      WHERE x.access_slug = 'pdsmrspro' AND x.domain <> 'smrspro.prideseotools.com'
   );

INSERT INTO products (website_id, product_name, product_ids_json)
SELECT w.id, w.name, '["5"]'
  FROM websites w
 WHERE w.domain = 'smrspro.prideseotools.com'
   AND NOT EXISTS (SELECT 1 FROM products p WHERE p.website_id = w.id);

UPDATE products p
JOIN websites w ON w.id = p.website_id
SET p.product_ids_json = '["5"]', p.product_name = w.name
WHERE w.domain = 'smrspro.prideseotools.com';

INSERT IGNORE INTO operator_websites (operator_id, website_id)
SELECT o.id, w.id
  FROM operators o
  JOIN websites w ON w.domain = 'smrspro.prideseotools.com'
 WHERE o.username = 'Tanveer';

INSERT INTO telegram_routes (website_id, events_json)
SELECT w.id, '["logout","spam"]'
  FROM websites w
 WHERE w.domain = 'smrspro.prideseotools.com'
   AND NOT EXISTS (SELECT 1 FROM telegram_routes r WHERE r.website_id = w.id);

INSERT IGNORE INTO telegram_route_chats (route_id, destination_id)
SELECT r.id, d.id
  FROM telegram_routes r
  JOIN websites w ON w.id = r.website_id AND w.domain = 'smrspro.prideseotools.com'
  JOIN operators o ON o.username = 'Tanveer'
  JOIN telegram_destinations d ON d.reseller_id = o.id AND d.enabled = 1;

SELECT w.id, w.name, w.domain, w.access_slug, w.kind, w.default_limits_json, p.product_ids_json
FROM websites w
LEFT JOIN products p ON p.website_id = w.id
WHERE w.domain = 'smrspro.prideseotools.com';
