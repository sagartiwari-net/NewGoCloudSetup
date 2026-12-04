-- Replace old nxsm1-5 with working nnxsm1-5 hosts.
-- Button names stay nxsm1..nxsm5. Domains stay nnxsm*.upays.in.

-- 1) Free button slugs on old nxsm* hosts
UPDATE websites
SET access_slug = CONCAT('retired_', REPLACE(domain, '.upays.in', '')),
    name = CONCAT(REPLACE(REPLACE(name, ' (OLD)', ''), ' (OLD)', ''), ' (OLD)')
WHERE domain IN (
  'nxsm1.upays.in','nxsm2.upays.in','nxsm3.upays.in','nxsm4.upays.in','nxsm5.upays.in'
);

-- 2) Promote nnxsm* → production names + original button slugs
UPDATE websites SET name = 'NoxTools Semrush 1', access_slug = 'nxsm1' WHERE domain = 'nnxsm1.upays.in';
UPDATE websites SET name = 'NoxTools Semrush 2', access_slug = 'nxsm2' WHERE domain = 'nnxsm2.upays.in';
UPDATE websites SET name = 'NoxTools Semrush 3', access_slug = 'nxsm3' WHERE domain = 'nnxsm3.upays.in';
UPDATE websites SET name = 'NoxTools Semrush 4', access_slug = 'nxsm4' WHERE domain = 'nnxsm4.upays.in';
UPDATE websites SET name = 'NoxTools Semrush 5', access_slug = 'nxsm5' WHERE domain = 'nnxsm5.upays.in';

UPDATE accounts a
JOIN websites w ON w.id = a.website_id
SET a.name = w.name, a.status = 'active'
WHERE w.domain IN (
  'nnxsm1.upays.in','nnxsm2.upays.in','nnxsm3.upays.in','nnxsm4.upays.in','nnxsm5.upays.in'
);

UPDATE products p
JOIN websites w ON w.id = p.website_id
SET p.product_name = w.name, p.product_ids_json = '["5"]'
WHERE w.domain IN (
  'nnxsm1.upays.in','nnxsm2.upays.in','nnxsm3.upays.in','nnxsm4.upays.in','nnxsm5.upays.in'
);

-- 3) Delete dependents then old nxsm* website rows
DELETE l FROM account_cookie_links l
JOIN accounts a ON a.id = l.follower_account_id OR a.id = l.source_account_id
JOIN websites w ON w.id = a.website_id
WHERE w.domain IN (
  'nxsm1.upays.in','nxsm2.upays.in','nxsm3.upays.in','nxsm4.upays.in','nxsm5.upays.in'
);

DELETE s FROM live_sessions s
JOIN websites w ON w.id = s.website_id
WHERE w.domain IN (
  'nxsm1.upays.in','nxsm2.upays.in','nxsm3.upays.in','nxsm4.upays.in','nxsm5.upays.in'
);

DELETE p FROM products p
JOIN websites w ON w.id = p.website_id
WHERE w.domain IN (
  'nxsm1.upays.in','nxsm2.upays.in','nxsm3.upays.in','nxsm4.upays.in','nxsm5.upays.in'
);

DELETE a FROM accounts a
JOIN websites w ON w.id = a.website_id
WHERE w.domain IN (
  'nxsm1.upays.in','nxsm2.upays.in','nxsm3.upays.in','nxsm4.upays.in','nxsm5.upays.in'
);

DELETE ow FROM operator_websites ow
JOIN websites w ON w.id = ow.website_id
WHERE w.domain IN (
  'nxsm1.upays.in','nxsm2.upays.in','nxsm3.upays.in','nxsm4.upays.in','nxsm5.upays.in'
);

DELETE FROM websites
WHERE domain IN (
  'nxsm1.upays.in','nxsm2.upays.in','nxsm3.upays.in','nxsm4.upays.in','nxsm5.upays.in'
);

-- Verify
SELECT w.id, w.name, w.domain, w.access_slug, p.product_ids_json,
       CHAR_LENGTH(TRIM(a.cookie)) AS cookie_len, a.status
FROM websites w
LEFT JOIN products p ON p.website_id = w.id
LEFT JOIN accounts a ON a.website_id = w.id
WHERE w.domain LIKE '%nxsm%.upays.in' OR w.access_slug LIKE '%nxsm%'
ORDER BY w.domain;
