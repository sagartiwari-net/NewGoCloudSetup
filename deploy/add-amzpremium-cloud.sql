-- amzpremium.com: 10 cloud one-click tools on the same Go ports as *.upays.in.
-- Does NOT touch upays.in rows. Does NOT create a new reseller (managed via master / existing operator).
-- Note: Niche Scraper is already live as amzcnichs.amzpremium.com (recloud).

SET SESSION sql_mode = 'NO_ENGINE_SUBSTITUTION';

INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, access_slug)
SELECT t.id,
       v.name,
       v.domain,
       CONCAT('secret_', REPLACE(v.domain, '.', '_')),
       COALESCE(src.session_duration, 30),
       COALESCE(NULLIF(TRIM(src.default_limits_json), ''), '{}'),
       1,
       v.slug
  FROM (
        SELECT 'Helium 10' tool_name, 'AmzPremium Helium 10' name, 'hhlm.amzpremium.com' domain, 'hhlm.upays.in' owner, 'amphhlm' slug
        UNION ALL SELECT 'ChatGPT', 'AmzPremium ChatGPT Cloud', 'cgpt.amzpremium.com', 'cgpt.upays.in', 'ampcgpt'
        UNION ALL SELECT 'eRank', 'AmzPremium eRank', 'ernk.amzpremium.com', 'ernk.upays.in', 'ampernk'
        UNION ALL SELECT 'Helium Learning', 'AmzPremium Helium Learning', 'hlml.amzpremium.com', 'hlml.upays.in', 'amphlml'
        UNION ALL SELECT 'Jungle Scout', 'AmzPremium Jungle Scout', 'jngl.amzpremium.com', 'jngl.upays.in', 'ampjngl'
        UNION ALL SELECT 'SellerAmp', 'AmzPremium SellerAmp Cloud', 'sas1.amzpremium.com', 'sllr.upays.in', 'ampsllr'
        UNION ALL SELECT 'Zik Analytics', 'AmzPremium Zik Analytics', 'zknl.amzpremium.com', 'zknl.upays.in', 'ampzknl'
        UNION ALL SELECT 'Canva', 'AmzPremium Canva', 'cnva.amzpremium.com', 'cnva.upays.in', 'ampcnva'
        UNION ALL SELECT 'Grammarly', 'AmzPremium Grammarly', 'grmm.amzpremium.com', 'grmm.upays.in', 'ampgrmm'
        UNION ALL SELECT 'Envato', 'AmzPremium Envato Cloud', 'envt.amzpremium.com', 'envt.upays.in', 'ampenvt'
       ) v
  JOIN tools t ON t.name = v.tool_name
  LEFT JOIN websites src ON src.domain = v.owner
 WHERE NOT EXISTS (SELECT 1 FROM websites x WHERE x.domain = v.domain)
   AND NOT EXISTS (SELECT 1 FROM websites x WHERE x.access_slug = v.slug);

INSERT INTO products (website_id, product_name, product_ids_json)
SELECT w.id, w.name, '["amzpremium"]'
  FROM websites w
 WHERE w.domain LIKE '%.amzpremium.com'
   AND NOT EXISTS (SELECT 1 FROM products p WHERE p.website_id = w.id);
