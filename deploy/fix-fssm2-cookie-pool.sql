-- Force-copy fssm1 cookie onto fssm2 and keep the pool link.
-- Run on server:
--   source /www/wwwroot/gt4rents.com/_secrets/mysql.env
--   mysql -ugt4rents -p"$GT4RENTS_MYSQL_PASSWORD" gt4rents < deploy/fix-fssm2-cookie-pool.sql

UPDATE accounts dst
JOIN websites w2 ON w2.id = dst.website_id AND w2.domain IN ('fssm2.upays.in','fssm2.gt4rents.com')
JOIN websites w1 ON w1.domain IN ('fssm1.upays.in','fssm1.gt4rents.com')
JOIN accounts src ON src.website_id = w1.id
SET dst.cookie = src.cookie,
    dst.status = 'active',
    dst.failure_count = 0,
    dst.cookie_updated_at = UTC_TIMESTAMP(),
    dst.user_agent_id = src.user_agent_id,
    dst.user_agent = src.user_agent
WHERE TRIM(COALESCE(src.cookie,'')) <> '';

INSERT INTO account_cookie_links (follower_account_id, source_account_id, created_at)
SELECT dst.id, src.id, UTC_TIMESTAMP()
FROM websites w2
JOIN accounts dst ON dst.website_id = w2.id
JOIN websites w1 ON w1.domain IN ('fssm1.upays.in','fssm1.gt4rents.com')
JOIN accounts src ON src.website_id = w1.id
WHERE w2.domain IN ('fssm2.upays.in','fssm2.gt4rents.com')
  AND NOT EXISTS (SELECT 1 FROM account_cookie_links l WHERE l.follower_account_id = dst.id)
LIMIT 1;

UPDATE account_cookie_links l
JOIN accounts dst ON dst.id = l.follower_account_id
JOIN websites w2 ON w2.id = dst.website_id AND w2.domain IN ('fssm2.upays.in','fssm2.gt4rents.com')
JOIN websites w1 ON w1.domain IN ('fssm1.upays.in','fssm1.gt4rents.com')
JOIN accounts src ON src.website_id = w1.id
SET l.source_account_id = src.id
WHERE l.follower_account_id = dst.id;

SELECT w.domain, a.id, a.status, CHAR_LENGTH(TRIM(a.cookie)) AS cookie_len, l.source_account_id
FROM websites w
JOIN accounts a ON a.website_id = w.id
LEFT JOIN account_cookie_links l ON l.follower_account_id = a.id
WHERE w.domain IN ('fssm1.upays.in','fssm2.upays.in')
ORDER BY w.domain;
