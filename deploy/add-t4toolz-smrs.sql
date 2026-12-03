-- T4 Toolz Semrush (wildcard *.t4toolz.com already on box).
-- smrs.t4toolz.com → 5141 (slug t4smrs)
-- Product id ["5"] as requested. No accounts — map cookies in panel.
-- Assigns same reseller(s) that already own ah2.t4toolz.com.

SET SESSION sql_mode = 'NO_ENGINE_SUBSTITUTION';

INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, access_slug)
SELECT t.id,
       'T4 Toolz Semrush',
       'smrs.t4toolz.com',
       'secret_smrs_t4toolz_com',
       COALESCE(src.session_duration, 30),
       COALESCE(NULLIF(TRIM(src.default_limits_json), ''), '{}'),
       1,
       't4smrs'
  FROM tools t
  LEFT JOIN websites src ON src.domain = 'smrs.upays.in'
 WHERE t.name = 'Semrush'
   AND NOT EXISTS (SELECT 1 FROM websites x WHERE x.domain = 'smrs.t4toolz.com')
   AND NOT EXISTS (SELECT 1 FROM websites x WHERE x.access_slug = 't4smrs');

UPDATE websites SET access_slug = 't4smrs', name = 'T4 Toolz Semrush'
 WHERE domain = 'smrs.t4toolz.com'
   AND (access_slug IS NULL OR TRIM(access_slug) = '' OR access_slug = 'smrs')
   AND NOT EXISTS (SELECT 1 FROM websites x WHERE x.access_slug = 't4smrs' AND x.domain <> 'smrs.t4toolz.com');

INSERT INTO products (website_id, product_name, product_ids_json)
SELECT w.id, w.name, '["5"]'
  FROM websites w
 WHERE w.domain = 'smrs.t4toolz.com'
   AND NOT EXISTS (SELECT 1 FROM products p WHERE p.website_id = w.id);

UPDATE products p
JOIN websites w ON w.id = p.website_id
SET p.product_ids_json = '["5"]', p.product_name = w.name
WHERE w.domain = 'smrs.t4toolz.com';

INSERT IGNORE INTO operator_websites (operator_id, website_id)
SELECT ow.operator_id, w.id
  FROM websites w
  JOIN operator_websites ow ON ow.website_id = (SELECT id FROM websites WHERE domain = 'ah2.t4toolz.com' LIMIT 1)
 WHERE w.domain = 'smrs.t4toolz.com';

INSERT INTO telegram_routes (website_id, events_json)
SELECT w.id, '["logout","spam"]'
  FROM websites w
 WHERE w.domain = 'smrs.t4toolz.com'
   AND NOT EXISTS (SELECT 1 FROM telegram_routes r WHERE r.website_id = w.id);

INSERT IGNORE INTO telegram_route_chats (route_id, destination_id)
SELECT r.id, d.id
  FROM telegram_routes r
  JOIN websites w ON w.id = r.website_id AND w.domain = 'smrs.t4toolz.com'
  JOIN operator_websites ow ON ow.website_id = w.id
  JOIN telegram_destinations d ON d.reseller_id = ow.operator_id AND d.enabled = 1;

SELECT w.id, w.name, w.domain, w.access_slug, p.product_ids_json
FROM websites w
LEFT JOIN products p ON p.website_id = w.id
WHERE w.domain = 'smrs.t4toolz.com';
