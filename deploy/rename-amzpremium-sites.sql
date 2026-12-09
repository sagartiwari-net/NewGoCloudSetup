-- Rename OUR amzpremium.com sites (websites, their accounts and products) with a domain tag:
--   "AmzPremium Helium 10"  ->  "[amzpremium.com] Helium 10"
-- Reason: amzpremiumsoftware.com (AmzPremiumToolz) sites use the same names, so the panel
-- showed two rows called "AmzPremium eRank" etc. and cookies could go to the wrong site.
--
-- Touches ONLY *.amzpremium.com. Does NOT touch *.amzpremiumsoftware.com or *.upays.in.
-- Does NOT change cookies, pools, links, slugs, ports or domains.
-- Rerun-safe: rows already starting with "[amzpremium.com]" are skipped.

SET SESSION sql_mode = 'NO_ENGINE_SUBSTITUTION';

-- 1. accounts whose name equals their website name
UPDATE accounts a
  JOIN websites w ON w.id = a.website_id
   SET a.name = CASE WHEN w.name LIKE 'AmzPremium %'
                     THEN CONCAT('[amzpremium.com] ', SUBSTRING(w.name, 12))
                     ELSE CONCAT('[amzpremium.com] ', w.name) END
 WHERE w.domain LIKE '%.amzpremium.com'
   AND a.name = w.name
   AND a.name NOT LIKE '[amzpremium.com]%';

-- 2. products whose name equals their website name
UPDATE products p
  JOIN websites w ON w.id = p.website_id
   SET p.product_name = CASE WHEN w.name LIKE 'AmzPremium %'
                             THEN CONCAT('[amzpremium.com] ', SUBSTRING(w.name, 12))
                             ELSE CONCAT('[amzpremium.com] ', w.name) END
 WHERE w.domain LIKE '%.amzpremium.com'
   AND p.product_name = w.name
   AND p.product_name NOT LIKE '[amzpremium.com]%';

-- 3. the websites themselves (run last, after accounts/products matched on the old name)
UPDATE websites
   SET name = CASE WHEN name LIKE 'AmzPremium %'
                   THEN CONCAT('[amzpremium.com] ', SUBSTRING(name, 12))
                   ELSE CONCAT('[amzpremium.com] ', name) END
 WHERE domain LIKE '%.amzpremium.com'
   AND name NOT LIKE '[amzpremium.com]%';
