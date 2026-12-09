-- amzpremium.com: 8 Amztoolsconsultant recloud mirrors on the same Go ports as *.upays.in.
-- Does NOT touch upays.in rows. Does NOT create a new reseller (managed via master / existing operator).
-- Cookies remain on amzc*.upays.in (existing Amztoolsconsultant automation feeds both domains).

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
        UNION ALL SELECT 'amzccg.upays.in', 'AmzPremium ChatGPT (Recloud)', 'amzccg.amzpremium.com', 'ampamzccg'
        UNION ALL SELECT 'amzcft.upays.in', 'AmzPremium Freedom Ticket', 'amzcft.amzpremium.com', 'ampamzcft'
        UNION ALL SELECT 'amzcnichs.upays.in', 'AmzPremium Niche Scraper', 'amzcnichs.amzpremium.com', 'ampamzcnichs'
        UNION ALL SELECT 'amzcenv.upays.in', 'AmzPremium Envato', 'amzcenv.amzpremium.com', 'ampamzcenv'
       ) v
  JOIN websites src ON src.domain = v.owner
 WHERE NOT EXISTS (SELECT 1 FROM websites x WHERE x.domain = v.domain)
   AND NOT EXISTS (SELECT 1 FROM websites x WHERE x.access_slug = v.slug);

INSERT INTO products (website_id, product_name, product_ids_json)
SELECT w.id, w.name, '["amzpremium"]'
  FROM websites w
 WHERE w.domain LIKE '%.amzpremium.com'
   AND NOT EXISTS (SELECT 1 FROM products p WHERE p.website_id = w.id);
