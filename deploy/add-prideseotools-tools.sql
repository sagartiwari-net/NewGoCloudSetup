-- Tanveer / PrideSeoTools one-click tools on *.prideseotools.com.
-- Same ports as the owner upays hosts. No accounts — map cookies in the panel.
-- Product ids are the aMember ids from the Tanveer tool list.
-- Existing product_ids_json is not overwritten.

SET SESSION sql_mode = 'NO_ENGINE_SUBSTITUTION';

INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, access_slug)
SELECT t.id, s.name, s.domain, s.secret, COALESCE(src.session_duration, 30),
       COALESCE(NULLIF(TRIM(src.default_limits_json), ''), '{}'), 1, s.slug
  FROM (
    SELECT 'AnswerThePublic' AS tool, 'Tanveer AnswerThePublic' AS name, 'nswr.prideseotools.com' AS domain, 'nswr.upays.in' AS owner, 'pdnswr' AS slug, 'secret_nswr_prideseotools_com' AS secret
    UNION ALL SELECT 'Canva', 'Tanveer Canva', 'cnva.prideseotools.com', 'cnva.upays.in', 'pdcnva', 'secret_cnva_prideseotools_com'
    UNION ALL SELECT 'ChatGPT', 'Tanveer ChatGPT', 'cgpt.prideseotools.com', 'cgpt.upays.in', 'pdcgpt', 'secret_cgpt_prideseotools_com'
    UNION ALL SELECT 'Envato', 'Tanveer Envato', 'envt.prideseotools.com', 'envt.upays.in', 'pdenvt', 'secret_envt_prideseotools_com'
    UNION ALL SELECT 'Grammarly', 'Tanveer Grammarly', 'grmm.prideseotools.com', 'grmm.upays.in', 'pdgrmm', 'secret_grmm_prideseotools_com'
    UNION ALL SELECT 'Helium 10', 'Tanveer Helium 10', 'hhlm.prideseotools.com', 'hhlm.upays.in', 'pdhhlm', 'secret_hhlm_prideseotools_com'
    UNION ALL SELECT 'Jasper', 'Tanveer Jasper', 'jspr.prideseotools.com', 'jspr.upays.in', 'pdjspr', 'secret_jspr_prideseotools_com'
    UNION ALL SELECT 'Jungle Scout', 'Tanveer Jungle Scout', 'jngl.prideseotools.com', 'jngl.upays.in', 'pdjngl', 'secret_jngl_prideseotools_com'
    UNION ALL SELECT 'Leonardo', 'Tanveer Leonardo', 'lnrd.prideseotools.com', 'lnrd.upays.in', 'pdlnrd', 'secret_lnrd_prideseotools_com'
    UNION ALL SELECT 'Placeit', 'Tanveer Placeit', 'plct.prideseotools.com', 'plct.upays.in', 'pdplct', 'secret_plct_prideseotools_com'
    UNION ALL SELECT 'QuillBot', 'Tanveer QuillBot', 'qllb.prideseotools.com', 'qllb.upays.in', 'pdqllb', 'secret_qllb_prideseotools_com'
    UNION ALL SELECT 'SellerAmp', 'Tanveer SellerAmp', 'sllr.prideseotools.com', 'sllr.upays.in', 'pdsllr', 'secret_sllr_prideseotools_com'
    UNION ALL SELECT 'SeoSite Checkup', 'Tanveer SEO Site Checkup', 'sstc.prideseotools.com', 'sstc.upays.in', 'pdsstc', 'secret_sstc_prideseotools_com'
    UNION ALL SELECT 'Similarweb', 'Tanveer Similarweb', 'smlr.prideseotools.com', 'smlr.upays.in', 'pdsmlr', 'secret_smlr_prideseotools_com'
    UNION ALL SELECT 'SpyFu', 'Tanveer SpyFu', 'spyf.prideseotools.com', 'spyf.upays.in', 'pdspyf', 'secret_spyf_prideseotools_com'
    UNION ALL SELECT 'Storybase', 'Tanveer Storybase', 'stry.prideseotools.com', 'stry.upays.in', 'pdstry', 'secret_stry_prideseotools_com'
    UNION ALL SELECT 'WriteHuman', 'Tanveer WriteHuman', 'wrth.prideseotools.com', 'wrth.upays.in', 'pdwrth', 'secret_wrth_prideseotools_com'
    UNION ALL SELECT 'Zik Analytics', 'Tanveer Zik Analytics', 'zknl.prideseotools.com', 'zknl.upays.in', 'pdzknl', 'secret_zknl_prideseotools_com'
    UNION ALL SELECT 'Sell The Trend', 'Tanveer Sell The Trend', 'sllt.prideseotools.com', 'sllt.upays.in', 'pdsllt', 'secret_sllt_prideseotools_com'
    UNION ALL SELECT 'Ubersuggest', 'Tanveer Ubersuggest', 'brsg.prideseotools.com', 'brsg.upays.in', 'pdbrsg', 'secret_brsg_prideseotools_com'
  ) s
  JOIN tools t ON t.name = s.tool
  LEFT JOIN websites src ON src.domain = s.owner
 WHERE NOT EXISTS (SELECT 1 FROM websites x WHERE x.domain = s.domain)
   AND NOT EXISTS (SELECT 1 FROM websites x WHERE x.access_slug = s.slug);

INSERT INTO products (website_id, product_name, product_ids_json)
SELECT w.id, w.name, s.product
  FROM websites w
  JOIN (
    SELECT 'nswr.prideseotools.com' AS domain, '["2"]' AS product
    UNION ALL SELECT 'cnva.prideseotools.com', '["4"]'
    UNION ALL SELECT 'cgpt.prideseotools.com', '["5"]'
    UNION ALL SELECT 'envt.prideseotools.com', '["14"]'
    UNION ALL SELECT 'grmm.prideseotools.com', '["21"]'
    UNION ALL SELECT 'hhlm.prideseotools.com', '["22"]'
    UNION ALL SELECT 'jspr.prideseotools.com', '["25"]'
    UNION ALL SELECT 'jngl.prideseotools.com', '["27"]'
    UNION ALL SELECT 'lnrd.prideseotools.com', '["28"]'
    UNION ALL SELECT 'plct.prideseotools.com', '["35"]'
    UNION ALL SELECT 'qllb.prideseotools.com', '["38"]'
    UNION ALL SELECT 'sllr.prideseotools.com', '["44"]'
    UNION ALL SELECT 'sstc.prideseotools.com', '["46"]'
    UNION ALL SELECT 'smlr.prideseotools.com', '["50"]'
    UNION ALL SELECT 'spyf.prideseotools.com', '["53"]'
    UNION ALL SELECT 'stry.prideseotools.com', '["54"]'
    UNION ALL SELECT 'wrth.prideseotools.com', '["60"]'
    UNION ALL SELECT 'zknl.prideseotools.com', '["61"]'
    -- Real aMember ids not known yet: set them in Product Mapping.
    UNION ALL SELECT 'sllt.prideseotools.com', '["prideseotools"]'
    UNION ALL SELECT 'brsg.prideseotools.com', '["prideseotools"]'
  ) s ON s.domain = w.domain
 WHERE NOT EXISTS (SELECT 1 FROM products p WHERE p.website_id = w.id);

UPDATE websites w
  JOIN (
    SELECT 'nswr.prideseotools.com' AS domain, 'pdnswr' AS slug
    UNION ALL SELECT 'cnva.prideseotools.com', 'pdcnva'
    UNION ALL SELECT 'cgpt.prideseotools.com', 'pdcgpt'
    UNION ALL SELECT 'envt.prideseotools.com', 'pdenvt'
    UNION ALL SELECT 'grmm.prideseotools.com', 'pdgrmm'
    UNION ALL SELECT 'hhlm.prideseotools.com', 'pdhhlm'
    UNION ALL SELECT 'jspr.prideseotools.com', 'pdjspr'
    UNION ALL SELECT 'jngl.prideseotools.com', 'pdjngl'
    UNION ALL SELECT 'lnrd.prideseotools.com', 'pdlnrd'
    UNION ALL SELECT 'plct.prideseotools.com', 'pdplct'
    UNION ALL SELECT 'qllb.prideseotools.com', 'pdqllb'
    UNION ALL SELECT 'sllr.prideseotools.com', 'pdsllr'
    UNION ALL SELECT 'sstc.prideseotools.com', 'pdsstc'
    UNION ALL SELECT 'smlr.prideseotools.com', 'pdsmlr'
    UNION ALL SELECT 'spyf.prideseotools.com', 'pdspyf'
    UNION ALL SELECT 'stry.prideseotools.com', 'pdstry'
    UNION ALL SELECT 'wrth.prideseotools.com', 'pdwrth'
    UNION ALL SELECT 'zknl.prideseotools.com', 'pdzknl'
    UNION ALL SELECT 'sllt.prideseotools.com', 'pdsllt'
    UNION ALL SELECT 'brsg.prideseotools.com', 'pdbrsg'
  ) s ON s.domain = w.domain
  LEFT JOIN (
    SELECT id, domain, access_slug FROM websites
  ) taken ON taken.access_slug = s.slug AND taken.domain <> w.domain
   SET w.access_slug = s.slug
 WHERE (w.access_slug IS NULL OR TRIM(w.access_slug) = '')
   AND taken.id IS NULL;

INSERT IGNORE INTO operator_websites (operator_id, website_id)
SELECT o.id, w.id
  FROM operators o
  JOIN websites w ON w.domain LIKE '%.prideseotools.com'
 WHERE o.username = 'Tanveer'
   AND w.domain IN (
     'nswr.prideseotools.com','cnva.prideseotools.com','cgpt.prideseotools.com','envt.prideseotools.com',
     'grmm.prideseotools.com','hhlm.prideseotools.com','jspr.prideseotools.com','jngl.prideseotools.com',
     'lnrd.prideseotools.com','plct.prideseotools.com','qllb.prideseotools.com','sllr.prideseotools.com',
     'sstc.prideseotools.com','smlr.prideseotools.com','spyf.prideseotools.com','stry.prideseotools.com',
     'wrth.prideseotools.com','zknl.prideseotools.com','sllt.prideseotools.com','brsg.prideseotools.com'
   );

INSERT INTO telegram_routes (website_id, events_json)
SELECT w.id, '["logout","spam"]'
  FROM websites w
 WHERE w.domain IN (
     'nswr.prideseotools.com','cnva.prideseotools.com','cgpt.prideseotools.com','envt.prideseotools.com',
     'grmm.prideseotools.com','hhlm.prideseotools.com','jspr.prideseotools.com','jngl.prideseotools.com',
     'lnrd.prideseotools.com','plct.prideseotools.com','qllb.prideseotools.com','sllr.prideseotools.com',
     'sstc.prideseotools.com','smlr.prideseotools.com','spyf.prideseotools.com','stry.prideseotools.com',
     'wrth.prideseotools.com','zknl.prideseotools.com','sllt.prideseotools.com','brsg.prideseotools.com'
   )
   AND NOT EXISTS (SELECT 1 FROM telegram_routes r WHERE r.website_id = w.id);

INSERT IGNORE INTO telegram_route_chats (route_id, destination_id)
SELECT r.id, d.id
  FROM telegram_routes r
  JOIN websites w ON w.id = r.website_id
  JOIN operators o ON o.username = 'Tanveer'
  JOIN telegram_destinations d ON d.reseller_id = o.id AND d.enabled = 1
 WHERE w.domain IN (
     'nswr.prideseotools.com','cnva.prideseotools.com','cgpt.prideseotools.com','envt.prideseotools.com',
     'grmm.prideseotools.com','hhlm.prideseotools.com','jspr.prideseotools.com','jngl.prideseotools.com',
     'lnrd.prideseotools.com','plct.prideseotools.com','qllb.prideseotools.com','sllr.prideseotools.com',
     'sstc.prideseotools.com','smlr.prideseotools.com','spyf.prideseotools.com','stry.prideseotools.com',
     'wrth.prideseotools.com','zknl.prideseotools.com','sllt.prideseotools.com','brsg.prideseotools.com'
   );

SELECT w.id, w.name, w.domain, w.access_slug, p.product_ids_json
  FROM websites w
  LEFT JOIN products p ON p.website_id = w.id
 WHERE w.domain IN (
     'nswr.prideseotools.com','cnva.prideseotools.com','cgpt.prideseotools.com','envt.prideseotools.com',
     'grmm.prideseotools.com','hhlm.prideseotools.com','jspr.prideseotools.com','jngl.prideseotools.com',
     'lnrd.prideseotools.com','plct.prideseotools.com','qllb.prideseotools.com','sllr.prideseotools.com',
     'sstc.prideseotools.com','smlr.prideseotools.com','spyf.prideseotools.com','stry.prideseotools.com',
     'wrth.prideseotools.com','zknl.prideseotools.com','sllt.prideseotools.com','brsg.prideseotools.com'
   )
 ORDER BY w.domain;
