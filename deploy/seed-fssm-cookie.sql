-- Seed PHPSESSID onto fssm1 + fssm2 recloud accounts (cookie.json is gitignored).
UPDATE accounts a
JOIN websites w ON w.id = a.website_id
SET a.cookie = '[{"domain":".5starseotools.com","hostOnly":false,"httpOnly":true,"name":"PHPSESSID","path":"/","secure":true,"value":"ccc1342b11b566f8fc32c901a50bf963"}]',
    a.status = 'active',
    a.cookie_updated_at = UTC_TIMESTAMP()
WHERE w.domain IN ('fssm1.upays.in','fssm2.upays.in')
  AND (TRIM(a.cookie) = '' OR a.cookie IS NULL OR CHAR_LENGTH(TRIM(a.cookie)) < 20);

SELECT w.domain, a.id, CHAR_LENGTH(TRIM(a.cookie)) AS cookie_len, a.status
FROM websites w
JOIN accounts a ON a.website_id = w.id
WHERE w.domain IN ('fssm1.upays.in','fssm2.upays.in');
