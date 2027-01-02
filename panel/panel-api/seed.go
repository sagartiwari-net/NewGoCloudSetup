package main

import (
	"database/sql"
	"encoding/json"
	"log"
	"strconv"
	"strings"
)

type limitDef struct {
	Key       string `json:"key"`
	Label     string `json:"label"`
	ResetDays int    `json:"reset_days"`
}

type seedTool struct {
	slug     string
	name     string
	port     string
	category string
	limits   []limitDef
}

var credits = []limitDef{{Key: "credits", Label: "Credits", ResetDays: 1}}
var writeHumanLimits = []limitDef{
	{Key: "words", Label: "Words", ResetDays: 1},
	{Key: "images", Label: "Images", ResetDays: 1},
}
var wordLimits = []limitDef{{Key: "words", Label: "Words", ResetDays: 1}}
var checkLimits = []limitDef{{Key: "checks", Label: "Checks", ResetDays: 1}}
var creditsExports = []limitDef{
	{Key: "credits", Label: "Credits", ResetDays: 1},
	{Key: "exports", Label: "Exports", ResetDays: 7},
}

// "Ahrefs with cache" is its own tool next to the old "Ahrefs": the old websites keep their two limits.
var ahrefsCacheLimits = []limitDef{
	{Key: "credits", Label: "Credits", ResetDays: 1},
	{Key: "exports", Label: "Exports", ResetDays: 7},
	{Key: "exports_daily", Label: "Daily exports", ResetDays: 1},
}

const ahrefsCacheToolName = "Ahrefs with cache"

var localTools = []seedTool{
	{"canva", "Canva", "4501", "design", nil},
	{"jasper", "Jasper", "4511", "ai", nil},
	{"copywritely", "Copywritely", "4521", "ai", nil},
	{"ilovepdf", "iLovePDF", "4531", "tools", nil},
	{"piktochart", "Piktochart", "4541", "design", nil},
	{"storybase", "Storybase", "4551", "ai", nil},
	{"woorank", "WooRank", "4561", "seo", nil},
	{"linkedin-learning", "LinkedIn Learning", "4571", "learning", nil},
	{"vistacreate", "VistaCreate", "4581", "design", nil},
	{"sellthetrend", "Sell The Trend", "4591", "commerce", nil},
	{"leonardo", "Leonardo", "4601", "ai", nil},
	{"placeit", "Placeit", "4611", "design", nil},
	{"creaitor", "Creaitor", "4621", "ai", nil},
	{"wordtune", "Wordtune", "4631", "ai", nil},
	{"epidemicsound", "Epidemic Sound", "4641", "audio", nil},
	{"merchinformer", "Merch Informer", "4651", "commerce", nil},
	{"seositecheckup", "SeoSite Checkup", "4661", "seo", nil},
	{"flexclip", "FlexClip", "4671", "video", nil},
	{"glorify", "Glorify", "4681", "design", nil},
	{"zonguru", "ZonGuru", "4691", "commerce", nil},
	{"coursera", "Coursera", "4701", "learning", nil},
	{"searchatlas", "Search Atlas", "4711", "seo", nil},
	{"screpy", "Screpy", "4721", "seo", nil},
	{"seobility", "Seobility", "4731", "seo", nil},
	{"copyspace", "Copyspace", "4741", "ai", nil},
	{"prezi", "Prezi", "4751", "design", nil},
	{"scite", "Scite", "4761", "learning", nil},
	{"shortform", "Shortform", "4771", "learning", nil},
	{"sketchgenius", "Sketch Genius", "4781", "design", nil},
	{"scribd", "Scribd", "4791", "learning", nil},
	{"seotesteronline", "SEO Tester Online", "4801", "seo", nil},
	{"rivalflow", "RivalFlow", "4811", "seo", nil},
	{"artistly", "Artistly", "4821", "ai", nil},
	{"grok", "Grok", "4831", "ai", nil},
	{"cramly", "Cramly", "4841", "learning", nil},
	{"educative", "Educative", "4851", "learning", nil},
	{"creattie", "Creattie", "4861", "design", nil},
	{"minvo", "Minvo", "4871", "video", nil},
	{"mojo", "Mojo", "4881", "video", nil},
	{"uncensoredchat", "Uncensored Chat", "4891", "ai", nil},
	{"pixlr", "Pixlr", "4901", "design", nil},
	{"grammarly", "Grammarly", "4911", "ai", nil},
	{"flaticon", "Flaticon", "4921", "design", nil},
	{"answerthepublic", "AnswerThePublic", "4931", "seo", nil},
	{"spyfu", "SpyFu", "4941", "seo", nil},
	{"kalodata", "Kalodata", "4951", "commerce", nil},
	{"ppspy", "PPSpy", "4961", "commerce", nil},
	{"storyblocks", "Storyblocks", "4971", "video", nil},
	{"syntx", "SYNTX", "4981", "ai", nil},
	{"fishaudio", "Fish Audio", "4991", "audio", nil},
	{"chatbotapp", "Chatbot App", "5001", "ai", nil},
	{"slidebean", "Slidebean", "5021", "design", nil},
	{"joggai", "JoggAI", "5031", "video", nil},
	{"videotoblog", "Video to Blog", "5041", "ai", nil},
	{"writecream", "WriteCream", "5051", "ai", nil},
	{"similarweb", "Similarweb", "5071", "seo", nil},
	{"branalyzer", "Branalyzer", "5081", "seo", nil},
	{"imgupscaler", "ImgUpscaler", "5091", "design", nil},
	{"perplexity", "Perplexity", "5101", "ai", nil},
	{"zebracat", "Zebracat", "5111", "video", nil},
	{"magnific", "Magnific", "5121", "design", nil},
	{"seobuddy", "SEO Buddy", "5131", "seo", nil},
	{"semrush", "Semrush", "5141", "seo", credits},
	{"chatgpt", "ChatGPT", "5151", "ai", credits},
	{"selleramp", "SellerAmp", "5161", "commerce", nil},
	{"claude-ai", "Claude AI", "5171", "ai", credits},
	{"airbrush", "Airbrush", "5181", "design", nil},
	{"erank", "eRank", "5191", "commerce", nil},
	{"helium10", "Helium 10", "5201", "commerce", nil},
	{"junglescout", "Jungle Scout", "5211", "commerce", nil},
	{"helium-learning", "Helium Learning", "5221", "learning", nil},
	{"indexification", "Indexification", "5231", "seo", nil},
	{"closerscopy", "ClosersCopy", "5241", "ai", nil},
	{"zikaanalytics", "Zik Analytics", "5251", "commerce", nil},
	{"envato", "Envato", "5261", "design", nil},
	{"digen", "Digen", "5271", "video", nil},
	{"ubersuggest", "Ubersuggest", "5281", "seo", nil},
	{"ahrefs", "Ahrefs", "5291", "seo", creditsExports},
	{"quillbot", "QuillBot", "5311", "ai", nil},
	{"writehuman", "WriteHuman", "5321", "ai", writeHumanLimits},
	{"wordhero", "WordHero", "5322", "ai", writeHumanLimits},
	{"pictory", "Pictory", "5331", "video", nil},
	{"ehunt", "EHunt", "6611", "commerce", nil},
	{"hixbypass", "HIX Bypass", "6612", "ai", wordLimits},
	{"academi", "Academi", "6614", "ai", checkLimits},
}

// Existing panel databases are not re-seeded. Insert QuillBot once so the
// Access tool list can open qllb.upays.in.
func ensureQuillbot(db *sql.DB) {
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM websites WHERE name='QuillBot' OR domain IN ('qllb.upays.in', 'quillbot.gt4rents.com', 'quillbot.upays.in', '127.0.0.1:5311')`).Scan(&n)
	if n > 0 {
		return
	}
	var toolID int64
	err := db.QueryRow(`SELECT id FROM tools WHERE name=?`, "QuillBot").Scan(&toolID)
	if err != nil {
		res, insErr := db.Exec(`INSERT INTO tools (name, category, limits_json) VALUES (?,?,?)`, "QuillBot", "ai", "[]")
		if insErr != nil {
			log.Printf("quillbot tool: %v", insErr)
			return
		}
		toolID, _ = res.LastInsertId()
	}
	res, err := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled)
		VALUES (?,?,?,?,30,?,1)`, toolID, "QuillBot", "qllb.upays.in", "secret_quillbot", "{}")
	if err != nil {
		log.Printf("quillbot website: %v", err)
		return
	}
	websiteID, _ := res.LastInsertId()
	_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, "QuillBot", `["5311"]`)
	log.Printf("added QuillBot website %d at qllb.upays.in", websiteID)
}

// Existing panel databases are not re-seeded. Insert WriteHuman once so the
// Access tool list can open wrth.upays.in.
func ensureWriteHuman(db *sql.DB) {
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM websites WHERE name='WriteHuman' OR domain IN ('wrth.upays.in', 'writehuman.gt4rents.com', 'writehuman.upays.in', '127.0.0.1:5321')`).Scan(&n)
	if n > 0 {
		return
	}
	limits, _ := json.Marshal(writeHumanLimits)
	var toolID int64
	err := db.QueryRow(`SELECT id FROM tools WHERE name=?`, "WriteHuman").Scan(&toolID)
	if err != nil {
		res, insErr := db.Exec(`INSERT INTO tools (name, category, limits_json) VALUES (?,?,?)`, "WriteHuman", "ai", string(limits))
		if insErr != nil {
			log.Printf("writehuman tool: %v", insErr)
			return
		}
		toolID, _ = res.LastInsertId()
	}
	defaults, _ := json.Marshal(map[string]int{"words": 10000, "images": 50})
	res, err := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled)
		VALUES (?,?,?,?,30,?,1)`, toolID, "WriteHuman", "wrth.upays.in", "secret_writehuman", string(defaults))
	if err != nil {
		log.Printf("writehuman website: %v", err)
		return
	}
	websiteID, _ := res.LastInsertId()
	_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, "WriteHuman", `["writehuman"]`)
	log.Printf("added WriteHuman website %d at wrth.upays.in", websiteID)
}

// Existing panel databases are not re-seeded. Insert WordHero once so the
// Access tool list can open wh.upays.in.
func ensureWordHero(db *sql.DB) {
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM websites WHERE name='WordHero' OR domain IN ('wh.upays.in', 'wordhero.gt4rents.com', 'wordhero.upays.in', '127.0.0.1:5322')`).Scan(&n)
	if n > 0 {
		return
	}
	limits, _ := json.Marshal(writeHumanLimits)
	var toolID int64
	err := db.QueryRow(`SELECT id FROM tools WHERE name=?`, "WordHero").Scan(&toolID)
	if err != nil {
		res, insErr := db.Exec(`INSERT INTO tools (name, category, limits_json) VALUES (?,?,?)`, "WordHero", "ai", string(limits))
		if insErr != nil {
			log.Printf("wordhero tool: %v", insErr)
			return
		}
		toolID, _ = res.LastInsertId()
	}
	defaults, _ := json.Marshal(map[string]int{"words": 10000, "images": 50})
	res, err := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, access_slug)
		VALUES (?,?,?,?,30,?,1,?)`, toolID, "WordHero", "wh.upays.in", "secret_wordhero", string(defaults), "wh")
	if err != nil {
		log.Printf("wordhero website: %v", err)
		return
	}
	websiteID, _ := res.LastInsertId()
	_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, "WordHero", `["wordhero"]`)
	log.Printf("added WordHero website %d at wh.upays.in (slug wh)", websiteID)
}

// Existing panel databases are not re-seeded. Insert Udemy once so the
// Access tool list can open udmy.upays.in.
func ensureUdemy(db *sql.DB) {
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM websites WHERE name='Udemy' OR domain IN ('udmy.upays.in', '127.0.0.1:4800')`).Scan(&n)
	if n > 0 {
		return
	}
	var toolID int64
	err := db.QueryRow(`SELECT id FROM tools WHERE name=?`, "Udemy").Scan(&toolID)
	if err != nil {
		res, insErr := db.Exec(`INSERT INTO tools (name, category) VALUES (?,?)`, "Udemy", "Learning")
		if insErr != nil {
			log.Printf("udemy tool: %v", insErr)
			return
		}
		toolID, _ = res.LastInsertId()
	}
	defaults, _ := json.Marshal(map[string]int{})
	res, err := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, access_slug)
		VALUES (?,?,?,?,30,?,1,?)`, toolID, "Udemy", "udmy.upays.in", "secret_udemy", string(defaults), "udmy")
	if err != nil {
		log.Printf("udemy website: %v", err)
		return
	}
	websiteID, _ := res.LastInsertId()
	_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, "Udemy", `["udemy"]`)
	log.Printf("added Udemy website %d at udmy.upays.in (slug udmy)", websiteID)
}

// Existing panel databases are not re-seeded. Insert TradingView once so the
// Access tool list can open trdv.upays.in.
func ensureTradingView(db *sql.DB) {
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM websites WHERE name='TradingView' OR domain IN ('trdv.upays.in', '127.0.0.1:5401')`).Scan(&n)
	if n > 0 {
		return
	}
	var toolID int64
	err := db.QueryRow(`SELECT id FROM tools WHERE name=?`, "TradingView").Scan(&toolID)
	if err != nil {
		res, insErr := db.Exec(`INSERT INTO tools (name, category) VALUES (?,?)`, "TradingView", "Trading")
		if insErr != nil {
			log.Printf("tradingview tool: %v", insErr)
			return
		}
		toolID, _ = res.LastInsertId()
	}
	defaults, _ := json.Marshal(map[string]int{})
	res, err := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, access_slug)
		VALUES (?,?,?,?,30,?,1,?)`, toolID, "TradingView", "trdv.upays.in", "secret_tradingview", string(defaults), "trdv")
	if err != nil {
		log.Printf("tradingview website: %v", err)
		return
	}
	websiteID, _ := res.LastInsertId()
	_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, "TradingView", `["tradingview"]`)
	log.Printf("added TradingView website %d at trdv.upays.in (slug trdv)", websiteID)
}

// Existing panel databases are not re-seeded. Insert Pictory once so the
// Access tool list can open pctr.upays.in.
func ensurePictory(db *sql.DB) {
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM websites WHERE name='Pictory' OR domain IN ('pctr.upays.in', 'pictory.gt4rents.com', 'pictory.upays.in', '127.0.0.1:5331')`).Scan(&n)
	if n > 0 {
		return
	}
	var toolID int64
	err := db.QueryRow(`SELECT id FROM tools WHERE name=?`, "Pictory").Scan(&toolID)
	if err != nil {
		res, insErr := db.Exec(`INSERT INTO tools (name, category, limits_json) VALUES (?,?,?)`, "Pictory", "video", "[]")
		if insErr != nil {
			log.Printf("pictory tool: %v", insErr)
			return
		}
		toolID, _ = res.LastInsertId()
	}
	res, err := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled)
		VALUES (?,?,?,?,30,?,1)`, toolID, "Pictory", "pctr.upays.in", "secret_pictory", "{}")
	if err != nil {
		log.Printf("pictory website: %v", err)
		return
	}
	websiteID, _ := res.LastInsertId()
	_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, "Pictory", `["pictory"]`)
	log.Printf("added Pictory website %d at pctr.upays.in", websiteID)
}

func ensureHixBypass(db *sql.DB) {
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM websites WHERE name='HIX Bypass' OR domain IN ('hixb.upays.in', 'hixbypass.gt4rents.com', '127.0.0.1:6612')`).Scan(&n)
	if n > 0 {
		return
	}
	limits, _ := json.Marshal(wordLimits)
	var toolID int64
	err := db.QueryRow(`SELECT id FROM tools WHERE name=?`, "HIX Bypass").Scan(&toolID)
	if err != nil {
		res, insErr := db.Exec(`INSERT INTO tools (name, category, limits_json) VALUES (?,?,?)`, "HIX Bypass", "ai", string(limits))
		if insErr != nil {
			log.Printf("hixbypass tool: %v", insErr)
			return
		}
		toolID, _ = res.LastInsertId()
	}
	defaults, _ := json.Marshal(map[string]int{"words": 10000})
	res, err := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, access_slug)
		VALUES (?,?,?,?,30,?,1,?)`, toolID, "HIX Bypass", "hixb.upays.in", "secret_hixbypass", string(defaults), "hixb")
	if err != nil {
		log.Printf("hixbypass website: %v", err)
		return
	}
	websiteID, _ := res.LastInsertId()
	_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, "HIX Bypass", `["hixbypass"]`)
	log.Printf("added HIX Bypass website %d at hixb.upays.in (slug hixb)", websiteID)
}

func ensureAcademi(db *sql.DB) {
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM websites WHERE name='Academi' OR domain IN ('acdm.upays.in', 'academi.gt4rents.com', '127.0.0.1:6614')`).Scan(&n)
	if n > 0 {
		return
	}
	limits, _ := json.Marshal(checkLimits)
	var toolID int64
	err := db.QueryRow(`SELECT id FROM tools WHERE name=?`, "Academi").Scan(&toolID)
	if err != nil {
		res, insErr := db.Exec(`INSERT INTO tools (name, category, limits_json) VALUES (?,?,?)`, "Academi", "ai", string(limits))
		if insErr != nil {
			log.Printf("academi tool: %v", insErr)
			return
		}
		toolID, _ = res.LastInsertId()
	}
	defaults, _ := json.Marshal(map[string]int{"checks": 20})
	res, err := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, access_slug)
		VALUES (?,?,?,?,30,?,1,?)`, toolID, "Academi", "acdm.upays.in", "secret_academi", string(defaults), "acdm")
	if err != nil {
		log.Printf("academi website: %v", err)
		return
	}
	websiteID, _ := res.LastInsertId()
	_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, "Academi", `["academi"]`)
	log.Printf("added Academi website %d at acdm.upays.in (slug acdm)", websiteID)
}

func ensureEHunt(db *sql.DB) {
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM websites WHERE name='EHunt' OR domain IN ('eht.upays.in', 'ehunt.gt4rents.com', 'ehunt.upays.in', '127.0.0.1:6611')`).Scan(&n)
	if n > 0 {
		return
	}
	var toolID int64
	err := db.QueryRow(`SELECT id FROM tools WHERE name=?`, "EHunt").Scan(&toolID)
	if err != nil {
		res, insErr := db.Exec(`INSERT INTO tools (name, category, limits_json) VALUES (?,?,?)`, "EHunt", "commerce", "[]")
		if insErr != nil {
			log.Printf("ehunt tool: %v", insErr)
			return
		}
		toolID, _ = res.LastInsertId()
	}
	res, err := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled)
		VALUES (?,?,?,?,30,?,1)`, toolID, "EHunt", "eht.upays.in", "secret_ehunt", "{}")
	if err != nil {
		log.Printf("ehunt website: %v", err)
		return
	}
	websiteID, _ := res.LastInsertId()
	_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, "EHunt", `["ehunt"]`)
	log.Printf("added EHunt website %d at eht.upays.in", websiteID)
}

func ensureVeo3(db *sql.DB) {
	_ = db
}

func defaultSeedLimit(key string) int {
	switch key {
	case "exports":
		return 20
	case "words":
		return 10000
	case "images":
		return 50
	default:
		return 100
	}
}

// The live WriteHuman row was inserted with a placeholder credits meter.
// Add the two real meters once, and leave any number already saved in the panel.
func ensureWriteHumanLimits(db *sql.DB) {
	rawDefs, _ := json.Marshal(writeHumanLimits)
	var toolID int
	var toolRaw string
	err := db.QueryRow(`SELECT id, COALESCE(limits_json, '') FROM tools WHERE name=?`, "WriteHuman").Scan(&toolID, &toolRaw)
	if err != nil {
		return
	}
	if !strings.Contains(toolRaw, `"words"`) {
		_, _ = db.Exec(`UPDATE tools SET limits_json=? WHERE id=?`, string(rawDefs), toolID)
	}
	rows, err := db.Query(`SELECT id, COALESCE(default_limits_json, '{}') FROM websites WHERE tool_id=?`, toolID)
	if err != nil {
		return
	}
	// SQLite runs on one connection, so finish reading before any UPDATE.
	current := map[int]string{}
	for rows.Next() {
		var id int
		var raw string
		if rows.Scan(&id, &raw) == nil {
			current[id] = raw
		}
	}
	rows.Close()
	for id, raw := range current {
		defaults := map[string]int{}
		_ = json.Unmarshal([]byte(raw), &defaults)
		changed := false
		if _, ok := defaults["words"]; !ok {
			defaults["words"] = 10000
			delete(defaults, "credits")
			changed = true
		}
		if _, ok := defaults["images"]; !ok {
			defaults["images"] = 50
			changed = true
		}
		if !changed {
			continue
		}
		encoded, err := json.Marshal(defaults)
		if err != nil {
			continue
		}
		_, _ = db.Exec(`UPDATE websites SET default_limits_json=? WHERE id=?`, string(encoded), id)
		log.Printf("WriteHuman website %d default limits set to 10000 words and 50 images", id)
	}
}

func ensureResellers(db *sql.DB) {
	type spec struct {
		name  string
		chats []string
		tools []string
	}
	groups := []spec{
		{"ToolWaly", []string{"ToolWaly 1", "ToolWaly 2", "ToolWaly 3"}, nil},
		{"SemrushToolz", []string{"SemrushToolz"}, []string{"Semrush", "ChatGPT", "Envato", "Ubersuggest", "Helium 10"}},
		{"SeoGroupBuy", []string{"SeoGroupBuy 1", "SeoGroupBuy 2"}, []string{"Semrush"}},
		{"AmzPremiumToolz", []string{"AmzPremiumToolz"}, []string{"Helium 10", "ChatGPT", "Claude AI"}},
		{"Tanveer", []string{"Tanveer 1"}, nil},
	}
	var semrushID int
	_ = db.QueryRow(`SELECT w.id FROM websites w JOIN tools t ON t.id=w.tool_id WHERE w.domain=?`, "127.0.0.1:5141").Scan(&semrushID)
	chatSeq := 2001
	for _, group := range groups {
		var existing int
		if db.QueryRow(`SELECT id FROM operators WHERE username=?`, group.name).Scan(&existing) == nil {
			continue
		}
		res, err := db.Exec(`INSERT INTO operators (username, password_hash, role, status) VALUES (?,?,?,?)`,
			group.name, hashPassword("toolsmandi"), "reseller", "active")
		if err != nil {
			log.Printf("reseller %s: %v", group.name, err)
			continue
		}
		opID, _ := res.LastInsertId()
		var destIDs []int
		for _, label := range group.chats {
			d, err := db.Exec(`INSERT INTO telegram_destinations (reseller_id, label, chat_id, enabled) VALUES (?,?,?,1)`,
				opID, label, "-100"+strconv.Itoa(chatSeq))
			chatSeq++
			if err != nil {
				continue
			}
			id, _ := d.LastInsertId()
			destIDs = append(destIDs, int(id))
		}
		var ownSites []int
		for _, toolName := range group.tools {
			var websiteID int
			err := db.QueryRow(`SELECT w.id FROM websites w JOIN tools t ON t.id=w.tool_id WHERE t.name=?`, toolName).Scan(&websiteID)
			if err != nil {
				continue
			}
			_, _ = db.Exec(`INSERT IGNORE INTO operator_websites (operator_id, website_id) VALUES (?,?)`, opID, websiteID)
			ownSites = append(ownSites, websiteID)
		}
		for _, websiteID := range ownSites {
			if group.name == "SeoGroupBuy" && websiteID == semrushID {
				continue
			}
			attachRoute(db, websiteID, destIDs)
		}
		if group.name == "SeoGroupBuy" && semrushID > 0 {
			attachRoute(db, semrushID, destIDs)
		}
	}
}

// ToolWaly uses the same tool ports as gt4rents, on its own domains.
// Cookies, limits, logs, and Telegram stay on these website rows.
func ensureToolWalySites(db *sql.DB) {
	type site struct {
		tool   string
		name   string
		domain string
		owner  string
	}
	sites := []site{
		{"Ahrefs", "ToolWaly Ahrefs", "refs.toolwaly.com", "refs.upays.in"},
		{"Semrush", "ToolWaly Semrush", "smrs.toolwaly.com", "smrs.upays.in"},
		{"Canva", "ToolWaly Canva", "cnva.toolwaly.com", "cnva.upays.in"},
		{"Grammarly", "ToolWaly Grammarly", "grammarly.toolwaly.com", "grmm.upays.in"},
		{"Envato", "ToolWaly Envato", "envt.toolwaly.com", "envt.upays.in"},
	}
	var opID int64
	if db.QueryRow(`SELECT id FROM operators WHERE username=?`, "ToolWaly").Scan(&opID) != nil || opID <= 0 {
		log.Printf("ToolWaly reseller is missing; websites were not assigned")
		return
	}
	var destIDs []int
	rows, err := db.Query(`SELECT id FROM telegram_destinations WHERE reseller_id=? AND enabled=1`, opID)
	if err == nil {
		for rows.Next() {
			var id int
			if rows.Scan(&id) == nil {
				destIDs = append(destIDs, id)
			}
		}
		rows.Close()
	}
	for _, site := range sites {
		var toolID int64
		if db.QueryRow(`SELECT id FROM tools WHERE name=?`, site.tool).Scan(&toolID) != nil || toolID <= 0 {
			log.Printf("ToolWaly %s: tool row missing", site.tool)
			continue
		}
		var websiteID int64
		err := db.QueryRow(`SELECT id FROM websites WHERE lower(trim(domain))=lower(trim(?))`, site.domain).Scan(&websiteID)
		if err != nil {
			limits := "{}"
			_ = db.QueryRow(`SELECT COALESCE(default_limits_json, '{}') FROM websites WHERE lower(trim(domain))=lower(trim(?))`, site.owner).Scan(&limits)
			if strings.TrimSpace(limits) == "" {
				limits = "{}"
			}
			res, insErr := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled)
				VALUES (?,?,?,?,30,?,1)`, toolID, site.name, site.domain, "secret_"+strings.ReplaceAll(site.domain, ".", "_"), limits)
			if insErr != nil {
				log.Printf("ToolWaly website %s: %v", site.domain, insErr)
				continue
			}
			websiteID, _ = res.LastInsertId()
			_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, site.name, `["toolwaly"]`)
			log.Printf("added %s website %d at %s", site.name, websiteID, site.domain)
		}
		_, _ = db.Exec(`INSERT IGNORE INTO operator_websites (operator_id, website_id) VALUES (?,?)`, opID, websiteID)
		if len(destIDs) > 0 {
			attachRoute(db, int(websiteID), destIDs)
		}
	}
	ensureToolWalyAhrefsCache(db, opID, destIDs)
}

// ensureToolWalyAhrefsCache adds "Ahrefs with cache" for ToolWaly next to their old Ahrefs. Same process
// (5391) and report cache; its own cookie, users and limits. No product is mapped, so nobody can open it
// until an admin maps one. Slug differs from the owner's "neref" because slugs are unique.
func ensureToolWalyAhrefsCache(db *sql.DB, opID int64, destIDs []int) {
	const domain, slug = "neref.toolwaly.com", "twneref"
	var toolID, websiteID int64
	if db.QueryRow(`SELECT id FROM tools WHERE name=?`, ahrefsCacheToolName).Scan(&toolID) != nil || toolID <= 0 {
		return
	}
	if db.QueryRow(`SELECT id FROM websites WHERE lower(trim(domain))=?`, domain).Scan(&websiteID) != nil {
		limits := ""
		_ = db.QueryRow(`SELECT COALESCE(default_limits_json, '') FROM websites WHERE lower(trim(domain))=?`, "neref.upays.in").Scan(&limits)
		if strings.TrimSpace(limits) == "" {
			limits = `{"credits":100,"exports":20,"exports_daily":10000}`
		}
		res, err := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, access_slug)
			VALUES (?,?,?,?,30,?,1,?)`, toolID, "ToolWaly Ahrefs with cache", domain, newSiteKey(), limits, slug)
		if err != nil {
			log.Printf("ToolWaly ahrefs cache website: %v", err)
			return
		}
		websiteID, _ = res.LastInsertId()
	}
	_, _ = db.Exec(`INSERT IGNORE INTO operator_websites (operator_id, website_id) VALUES (?,?)`, opID, websiteID)
	if len(destIDs) > 0 {
		attachRoute(db, int(websiteID), destIDs)
	}
}

// PrideSeoTools (Tanveer) Semrush Pro shares smrspro :5341 (auto_pool).
// Cookie + email via Account Pool. RankyTools sync is NOT seeded for this site.
func ensurePrideSeoToolsSmrsPro(db *sql.DB) {
	const (
		toolName = "Semrush"
		name     = "Tanveer Semrush Pro"
		domain   = "smrspro.prideseotools.com"
		owner    = "smrspro.upays.in"
		slug     = "pdsmrspro"
		secret   = "secret_smrspro_prideseotools_com"
		product  = `["5"]`
		kind     = "auto_pool"
	)
	fallbackLimits := `{"credits":50,"per_min_limit":10}`
	var toolID int64
	if db.QueryRow(`SELECT id FROM tools WHERE name=?`, toolName).Scan(&toolID) != nil || toolID <= 0 {
		log.Printf("PrideSeoTools Semrush Pro: tool row missing")
		return
	}
	limits := fallbackLimits
	sessionMinutes := 30
	_ = db.QueryRow(`SELECT COALESCE(NULLIF(TRIM(default_limits_json), ''), ?), COALESCE(session_duration, 30) FROM websites WHERE lower(trim(domain))=lower(trim(?))`, fallbackLimits, owner).
		Scan(&limits, &sessionMinutes)
	if strings.TrimSpace(limits) == "" || limits == "{}" {
		limits = fallbackLimits
	}
	if sessionMinutes < 1 {
		sessionMinutes = 30
	}
	var websiteID int64
	err := db.QueryRow(`SELECT id FROM websites WHERE lower(trim(domain))=lower(trim(?))`, domain).Scan(&websiteID)
	if err != nil {
		var taken int
		if db.QueryRow(`SELECT id FROM websites WHERE lower(access_slug)=?`, slug).Scan(&taken) == nil {
			log.Printf("PrideSeoTools Semrush Pro: button name %s already used by website %d", slug, taken)
			return
		}
		res, insErr := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, kind, upstream_url, access_slug)
			VALUES (?,?,?,?,?,?,1,?,?,?)`, toolID, name, domain, secret, sessionMinutes, limits, kind, "", slug)
		if insErr != nil {
			log.Printf("PrideSeoTools Semrush Pro website: %v", insErr)
			return
		}
		websiteID, _ = res.LastInsertId()
		_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, name, product)
		log.Printf("added %s website %d at %s (kind=%s)", name, websiteID, domain, kind)
	} else {
		_, _ = db.Exec(`UPDATE websites SET name=?, access_slug=?, kind=? WHERE id=?`, name, slug, kind, websiteID)
		// Never overwrite product_ids_json — Product Mapping edits must stick across API restarts.
		var productID int64
		if db.QueryRow(`SELECT id FROM products WHERE website_id=? ORDER BY id LIMIT 1`, websiteID).Scan(&productID) != nil || productID <= 0 {
			_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, name, product)
		}
	}
	var opID int64
	if db.QueryRow(`SELECT id FROM operators WHERE username=?`, "Tanveer").Scan(&opID) != nil || opID <= 0 {
		log.Printf("PrideSeoTools Semrush Pro: reseller Tanveer missing; website not assigned")
		return
	}
	_, _ = db.Exec(`INSERT IGNORE INTO operator_websites (operator_id, website_id) VALUES (?,?)`, opID, websiteID)
	var destIDs []int
	rows, err := db.Query(`SELECT id FROM telegram_destinations WHERE reseller_id=? AND enabled=1`, opID)
	if err == nil {
		for rows.Next() {
			var id int
			if rows.Scan(&id) == nil {
				destIDs = append(destIDs, id)
			}
		}
		rows.Close()
	}
	if len(destIDs) > 0 {
		attachRoute(db, int(websiteID), destIDs)
	}
}

// PrideSeoTools (Tanveer) one-click tools share the owner process and port.
// Each host gets its own website, product id, and later its own mapped cookie.
// Existing product mapping is left alone.
func ensurePrideSeoToolsTools(db *sql.DB) {
	type site struct {
		tool, name, domain, owner, slug, secret, product string
	}
	sites := []site{
		{"AnswerThePublic", "Tanveer AnswerThePublic", "nswr.prideseotools.com", "nswr.upays.in", "pdnswr", "secret_nswr_prideseotools_com", `["2"]`},
		{"Canva", "Tanveer Canva", "cnva.prideseotools.com", "cnva.upays.in", "pdcnva", "secret_cnva_prideseotools_com", `["4"]`},
		{"ChatGPT", "Tanveer ChatGPT", "cgpt.prideseotools.com", "cgpt.upays.in", "pdcgpt", "secret_cgpt_prideseotools_com", `["5"]`},
		{"Envato", "Tanveer Envato", "envt.prideseotools.com", "envt.upays.in", "pdenvt", "secret_envt_prideseotools_com", `["14"]`},
		{"Grammarly", "Tanveer Grammarly", "grmm.prideseotools.com", "grmm.upays.in", "pdgrmm", "secret_grmm_prideseotools_com", `["21"]`},
		{"Helium 10", "Tanveer Helium 10", "hhlm.prideseotools.com", "hhlm.upays.in", "pdhhlm", "secret_hhlm_prideseotools_com", `["22"]`},
		{"Jasper", "Tanveer Jasper", "jspr.prideseotools.com", "jspr.upays.in", "pdjspr", "secret_jspr_prideseotools_com", `["25"]`},
		{"Jungle Scout", "Tanveer Jungle Scout", "jngl.prideseotools.com", "jngl.upays.in", "pdjngl", "secret_jngl_prideseotools_com", `["27"]`},
		{"Leonardo", "Tanveer Leonardo", "lnrd.prideseotools.com", "lnrd.upays.in", "pdlnrd", "secret_lnrd_prideseotools_com", `["28"]`},
		{"Prezi", "Tanveer Prezi", "pprz.prideseotools.com", "pprz.upays.in", "pdpprz", "secret_pprz_prideseotools_com", `["5"]`},
		{"Academi", "Tanveer Academi", "acdm.prideseotools.com", "acdm.upays.in", "pdacdm", "secret_acdm_prideseotools_com", `["5"]`},
		{"Placeit", "Tanveer Placeit", "plct.prideseotools.com", "plct.upays.in", "pdplct", "secret_plct_prideseotools_com", `["35"]`},
		{"QuillBot", "Tanveer QuillBot", "qllb.prideseotools.com", "qllb.upays.in", "pdqllb", "secret_qllb_prideseotools_com", `["38"]`},
		{"SellerAmp", "Tanveer SellerAmp", "sllr.prideseotools.com", "sllr.upays.in", "pdsllr", "secret_sllr_prideseotools_com", `["44"]`},
		// The aMember ids of the next five are not known yet: the placeholder lets nobody in until Product Mapping has the real id.
		{"Sell The Trend", "Tanveer Sell The Trend", "sllt.prideseotools.com", "sllt.upays.in", "pdsllt", "secret_sllt_prideseotools_com", `["prideseotools"]`},
		{"Ubersuggest", "Tanveer Ubersuggest", "brsg.prideseotools.com", "brsg.upays.in", "pdbrsg", "secret_brsg_prideseotools_com", `["prideseotools"]`},
		{"Coursera", "Tanveer Coursera", "crsr.prideseotools.com", "crsr.upays.in", "pdcrsr", "secret_crsr_prideseotools_com", `["prideseotools"]`},
		{"Udemy", "Tanveer Udemy", "udmy.prideseotools.com", "udmy.upays.in", "pdudmy", "secret_udmy_prideseotools_com", `["prideseotools"]`},
		{"TradingView", "Tanveer TradingView", "trdv.prideseotools.com", "trdv.upays.in", "pdtrdv", "secret_trdv_prideseotools_com", `["prideseotools"]`},
		{"EHunt", "Tanveer EHunt", "eht.prideseotools.com", "eht.upays.in", "pdeht", "secret_eht_prideseotools_com", `["prideseotools"]`},
		{"WordHero", "Tanveer WordHero", "wh.prideseotools.com", "wh.upays.in", "pdwh", "secret_wh_prideseotools_com", `["prideseotools"]`},
		{"Scite", "Tanveer Scite", "ssct.prideseotools.com", "ssct.upays.in", "pdssct", "secret_ssct_prideseotools_com", `["prideseotools"]`},
		{"ClosersCopy", "Tanveer ClosersCopy", "clsr.prideseotools.com", "clsr.upays.in", "pdclsr", "secret_clsr_prideseotools_com", `["prideseotools"]`},
		{"Wordtune", "Tanveer Wordtune", "wrdt.prideseotools.com", "wrdt.upays.in", "pdwrdt", "secret_wrdt_prideseotools_com", `["prideseotools"]`},
		{"SeoSite Checkup", "Tanveer SEO Site Checkup", "sstc.prideseotools.com", "sstc.upays.in", "pdsstc", "secret_sstc_prideseotools_com", `["46"]`},
		{"Similarweb", "Tanveer Similarweb", "smlr.prideseotools.com", "smlr.upays.in", "pdsmlr", "secret_smlr_prideseotools_com", `["50"]`},
		{"SpyFu", "Tanveer SpyFu", "spyf.prideseotools.com", "spyf.upays.in", "pdspyf", "secret_spyf_prideseotools_com", `["53"]`},
		{"Storybase", "Tanveer Storybase", "stry.prideseotools.com", "stry.upays.in", "pdstry", "secret_stry_prideseotools_com", `["54"]`},
		{"WriteHuman", "Tanveer WriteHuman", "wrth.prideseotools.com", "wrth.upays.in", "pdwrth", "secret_wrth_prideseotools_com", `["60"]`},
		{"Zik Analytics", "Tanveer Zik Analytics", "zknl.prideseotools.com", "zknl.upays.in", "pdzknl", "secret_zknl_prideseotools_com", `["61"]`},
	}
	var opID int64
	if db.QueryRow(`SELECT id FROM operators WHERE username=?`, "Tanveer").Scan(&opID) != nil || opID <= 0 {
		log.Printf("PrideSeoTools tools: reseller Tanveer missing")
		return
	}
	var destIDs []int
	rows, err := db.Query(`SELECT id FROM telegram_destinations WHERE reseller_id=? AND enabled=1`, opID)
	if err == nil {
		for rows.Next() {
			var id int
			if rows.Scan(&id) == nil {
				destIDs = append(destIDs, id)
			}
		}
		rows.Close()
	}
	for _, site := range sites {
		var toolID int64
		if db.QueryRow(`SELECT id FROM tools WHERE name=?`, site.tool).Scan(&toolID) != nil || toolID <= 0 {
			log.Printf("PrideSeoTools %s: tool row missing", site.tool)
			continue
		}
		limits := "{}"
		sessionMinutes := 30
		_ = db.QueryRow(`SELECT COALESCE(default_limits_json, '{}'), COALESCE(session_duration, 30) FROM websites WHERE lower(trim(domain))=lower(trim(?))`, site.owner).Scan(&limits, &sessionMinutes)
		if strings.TrimSpace(limits) == "" {
			limits = "{}"
		}
		if sessionMinutes < 1 {
			sessionMinutes = 30
		}
		var websiteID int64
		err := db.QueryRow(`SELECT id FROM websites WHERE lower(trim(domain))=lower(trim(?))`, site.domain).Scan(&websiteID)
		if err != nil {
			var taken int
			if db.QueryRow(`SELECT id FROM websites WHERE lower(access_slug)=?`, site.slug).Scan(&taken) == nil {
				log.Printf("PrideSeoTools %s: button name %s already used by website %d", site.tool, site.slug, taken)
				continue
			}
			res, insErr := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, access_slug)
				VALUES (?,?,?,?,?,?,1,?)`, toolID, site.name, site.domain, site.secret, sessionMinutes, limits, site.slug)
			if insErr != nil {
				log.Printf("PrideSeoTools website %s: %v", site.domain, insErr)
				continue
			}
			websiteID, _ = res.LastInsertId()
			log.Printf("added %s website %d at %s", site.name, websiteID, site.domain)
		}
		var productID int64
		if db.QueryRow(`SELECT id FROM products WHERE website_id=? ORDER BY id LIMIT 1`, websiteID).Scan(&productID) != nil || productID <= 0 {
			_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, site.name, site.product)
		}
		_, _ = db.Exec(`INSERT OR IGNORE INTO operator_websites (operator_id, website_id) VALUES (?,?)`, opID, websiteID)
		_, _ = db.Exec(`INSERT IGNORE INTO operator_websites (operator_id, website_id) VALUES (?,?)`, opID, websiteID)
		if len(destIDs) > 0 {
			attachRoute(db, int(websiteID), destIDs)
		}
	}
}

// PrideSeoTools (Tanveer) Ahrefs shares the Ahrefs process. Button name pdrefs.
func ensurePrideSeoToolsAhrefs(db *sql.DB) {
	const domain = "refs.prideseotools.com"
	const slug = "pdrefs"
	const name = "Tanveer Ahrefs"
	var toolID int64
	if db.QueryRow(`SELECT id FROM tools WHERE name=?`, "Ahrefs").Scan(&toolID) != nil || toolID <= 0 {
		log.Printf("PrideSeoTools Ahrefs: tool row missing")
		return
	}
	limits := "{}"
	sessionMinutes := 30
	_ = db.QueryRow(`SELECT COALESCE(default_limits_json, '{}'), COALESCE(session_duration, 30) FROM websites WHERE lower(trim(domain)) IN ('refs.upays.in', 'refs.gt4rents.com') ORDER BY CASE WHEN domain LIKE '%.upays.in' THEN 0 ELSE 1 END LIMIT 1`).Scan(&limits, &sessionMinutes)
	if strings.TrimSpace(limits) == "" {
		limits = "{}"
	}
	if sessionMinutes < 1 {
		sessionMinutes = 30
	}
	var websiteID int64
	var currentSlug string
	err := db.QueryRow(`SELECT id, COALESCE(access_slug, '') FROM websites WHERE lower(trim(domain))=lower(trim(?))`, domain).Scan(&websiteID, &currentSlug)
	if err != nil {
		var taken int
		if db.QueryRow(`SELECT id FROM websites WHERE lower(access_slug)=?`, slug).Scan(&taken) == nil {
			log.Printf("PrideSeoTools Ahrefs: button name %s is already used by website %d", slug, taken)
			return
		}
		res, insErr := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, access_slug)
			VALUES (?,?,?,?,?,?,1,?)`, toolID, name, domain, "secret_refs_prideseotools_com", sessionMinutes, limits, slug)
		if insErr != nil {
			log.Printf("PrideSeoTools Ahrefs website: %v", insErr)
			return
		}
		websiteID, _ = res.LastInsertId()
		_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, name, `["prideseotools"]`)
		log.Printf("added %s website %d at %s", name, websiteID, domain)
	} else if strings.TrimSpace(currentSlug) == "" {
		var taken int
		if db.QueryRow(`SELECT id FROM websites WHERE lower(access_slug)=? AND id<>?`, slug, websiteID).Scan(&taken) != nil {
			_, _ = db.Exec(`UPDATE websites SET access_slug=?, name=? WHERE id=?`, slug, name, websiteID)
		}
	}
	var opID int64
	if db.QueryRow(`SELECT id FROM operators WHERE username=?`, "Tanveer").Scan(&opID) != nil || opID <= 0 {
		log.Printf("PrideSeoTools Ahrefs: reseller Tanveer missing; website not assigned")
		return
	}
	_, _ = db.Exec(`INSERT IGNORE INTO operator_websites (operator_id, website_id) VALUES (?,?)`, opID, websiteID)
	var destIDs []int
	rows, err := db.Query(`SELECT id FROM telegram_destinations WHERE reseller_id=? AND enabled=1`, opID)
	if err == nil {
		for rows.Next() {
			var id int
			if rows.Scan(&id) == nil {
				destIDs = append(destIDs, id)
			}
		}
		rows.Close()
	}
	if len(destIDs) > 0 {
		attachRoute(db, int(websiteID), destIDs)
	}
}

// T4 Toolz Ahrefs shares the Ahrefs process. Its own website keeps a separate cookie and the button name t4refs.
func ensureT4ToolzAhrefs(db *sql.DB) {
	const domain = "ah2.t4toolz.com"
	const slug = "t4refs"
	const name = "T4 Toolz Ahrefs"
	var toolID int64
	if db.QueryRow(`SELECT id FROM tools WHERE name=?`, "Ahrefs").Scan(&toolID) != nil || toolID <= 0 {
		log.Printf("T4 Toolz Ahrefs: tool row missing")
		return
	}
	limits := "{}"
	sessionMinutes := 30
	_ = db.QueryRow(`SELECT COALESCE(default_limits_json, '{}'), COALESCE(session_duration, 30) FROM websites WHERE lower(trim(domain)) IN ('refs.upays.in', 'refs.gt4rents.com') ORDER BY CASE WHEN domain LIKE '%.upays.in' THEN 0 ELSE 1 END LIMIT 1`).Scan(&limits, &sessionMinutes)
	if strings.TrimSpace(limits) == "" {
		limits = "{}"
	}
	if sessionMinutes < 1 {
		sessionMinutes = 30
	}
	var websiteID int64
	var currentSlug string
	err := db.QueryRow(`SELECT id, COALESCE(access_slug, '') FROM websites WHERE lower(trim(domain))=lower(trim(?))`, domain).Scan(&websiteID, &currentSlug)
	if err != nil {
		var taken int
		if db.QueryRow(`SELECT id FROM websites WHERE lower(access_slug)=?`, slug).Scan(&taken) == nil {
			log.Printf("T4 Toolz Ahrefs: button name %s is already used by website %d", slug, taken)
			return
		}
		res, insErr := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, access_slug)
			VALUES (?,?,?,?,?,?,1,?)`, toolID, name, domain, "secret_ah2_t4toolz_com", sessionMinutes, limits, slug)
		if insErr != nil {
			log.Printf("T4 Toolz Ahrefs website: %v", insErr)
			return
		}
		websiteID, _ = res.LastInsertId()
		_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, name, `["t4toolz"]`)
		log.Printf("added %s website %d at %s", name, websiteID, domain)
		return
	}
	if strings.TrimSpace(currentSlug) == slug {
		return
	}
	if strings.TrimSpace(currentSlug) != "" && strings.TrimSpace(currentSlug) != "ah2" {
		return
	}
	var taken int
	if db.QueryRow(`SELECT id FROM websites WHERE lower(access_slug)=? AND id<>?`, slug, websiteID).Scan(&taken) == nil {
		log.Printf("T4 Toolz Ahrefs: button name %s is already used by website %d", slug, taken)
		return
	}
	_, _ = db.Exec(`UPDATE websites SET access_slug=? WHERE id=?`, slug, websiteID)
}

// T4 Toolz ChatGPT + Claude share cgpt/clud ports; separate cookies + buttons t4cgpt / t4clud.
func ensureT4ToolzCgptClud(db *sql.DB) {
	type site struct {
		tool, name, domain, owner, slug, secret string
	}
	sites := []site{
		{"ChatGPT", "T4 Toolz ChatGPT", "cgpt.t4toolz.com", "cgpt.upays.in", "t4cgpt", "secret_cgpt_t4toolz_com"},
		{"Claude AI", "T4 Toolz Claude AI", "clud.t4toolz.com", "clud.upays.in", "t4clud", "secret_clud_t4toolz_com"},
	}
	var ownerWebsiteID int64
	_ = db.QueryRow(`SELECT id FROM websites WHERE lower(trim(domain))=lower(trim(?))`, "ah2.t4toolz.com").Scan(&ownerWebsiteID)
	var opIDs []int64
	if ownerWebsiteID > 0 {
		rows, err := db.Query(`SELECT operator_id FROM operator_websites WHERE website_id=?`, ownerWebsiteID)
		if err == nil {
			for rows.Next() {
				var id int64
				if rows.Scan(&id) == nil {
					opIDs = append(opIDs, id)
				}
			}
			rows.Close()
		}
	}
	for _, site := range sites {
		var toolID int64
		if db.QueryRow(`SELECT id FROM tools WHERE name=?`, site.tool).Scan(&toolID) != nil || toolID <= 0 {
			log.Printf("T4 Toolz %s: tool row missing", site.tool)
			continue
		}
		limits := "{}"
		sessionMinutes := 30
		_ = db.QueryRow(`SELECT COALESCE(default_limits_json, '{}'), COALESCE(session_duration, 30) FROM websites WHERE lower(trim(domain))=lower(trim(?))`, site.owner).Scan(&limits, &sessionMinutes)
		if strings.TrimSpace(limits) == "" {
			limits = "{}"
		}
		if sessionMinutes < 1 {
			sessionMinutes = 30
		}
		var websiteID int64
		err := db.QueryRow(`SELECT id FROM websites WHERE lower(trim(domain))=lower(trim(?))`, site.domain).Scan(&websiteID)
		if err != nil {
			var taken int
			if db.QueryRow(`SELECT id FROM websites WHERE lower(access_slug)=?`, site.slug).Scan(&taken) == nil {
				log.Printf("T4 Toolz %s: button name %s already used by website %d", site.tool, site.slug, taken)
				continue
			}
			res, insErr := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, access_slug)
				VALUES (?,?,?,?,?,?,1,?)`, toolID, site.name, site.domain, site.secret, sessionMinutes, limits, site.slug)
			if insErr != nil {
				log.Printf("T4 Toolz website %s: %v", site.domain, insErr)
				continue
			}
			websiteID, _ = res.LastInsertId()
			_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, site.name, `["t4toolz"]`)
			log.Printf("added %s website %d at %s", site.name, websiteID, site.domain)
		}
		for _, opID := range opIDs {
			_, _ = db.Exec(`INSERT IGNORE INTO operator_websites (operator_id, website_id) VALUES (?,?)`, opID, websiteID)
		}
	}
}

// T4 Toolz Semrush shares smrs port 5141; separate cookie + button t4smrs; product id 5.
func ensureT4ToolzSmrs(db *sql.DB) {
	const (
		toolName = "Semrush"
		name     = "T4 Toolz Semrush"
		domain   = "smrs.t4toolz.com"
		owner    = "smrs.upays.in"
		slug     = "t4smrs"
		secret   = "secret_smrs_t4toolz_com"
		product  = `["5"]`
	)
	var toolID int64
	if db.QueryRow(`SELECT id FROM tools WHERE name=?`, toolName).Scan(&toolID) != nil || toolID <= 0 {
		log.Printf("T4 Toolz Semrush: tool row missing")
		return
	}
	limits := "{}"
	sessionMinutes := 30
	_ = db.QueryRow(`SELECT COALESCE(default_limits_json, '{}'), COALESCE(session_duration, 30) FROM websites WHERE lower(trim(domain))=lower(trim(?))`, owner).Scan(&limits, &sessionMinutes)
	if strings.TrimSpace(limits) == "" {
		limits = "{}"
	}
	if sessionMinutes < 1 {
		sessionMinutes = 30
	}
	var ownerWebsiteID int64
	_ = db.QueryRow(`SELECT id FROM websites WHERE lower(trim(domain))=lower(trim(?))`, "ah2.t4toolz.com").Scan(&ownerWebsiteID)
	var opIDs []int64
	if ownerWebsiteID > 0 {
		rows, err := db.Query(`SELECT operator_id FROM operator_websites WHERE website_id=?`, ownerWebsiteID)
		if err == nil {
			for rows.Next() {
				var id int64
				if rows.Scan(&id) == nil {
					opIDs = append(opIDs, id)
				}
			}
			rows.Close()
		}
	}
	var websiteID int64
	err := db.QueryRow(`SELECT id FROM websites WHERE lower(trim(domain))=lower(trim(?))`, domain).Scan(&websiteID)
	if err != nil {
		var taken int
		if db.QueryRow(`SELECT id FROM websites WHERE lower(access_slug)=?`, slug).Scan(&taken) == nil {
			log.Printf("T4 Toolz Semrush: button name %s already used by website %d", slug, taken)
			return
		}
		res, insErr := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, access_slug)
			VALUES (?,?,?,?,?,?,1,?)`, toolID, name, domain, secret, sessionMinutes, limits, slug)
		if insErr != nil {
			log.Printf("T4 Toolz website %s: %v", domain, insErr)
			return
		}
		websiteID, _ = res.LastInsertId()
		_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, name, product)
		log.Printf("added %s website %d at %s", name, websiteID, domain)
	} else {
		_, _ = db.Exec(`UPDATE websites SET name=?, access_slug=? WHERE id=?`, name, slug, websiteID)
		// Keep manual Product Mapping IDs — only seed when the website has no products row yet.
		var productID int64
		if db.QueryRow(`SELECT id FROM products WHERE website_id=? ORDER BY id LIMIT 1`, websiteID).Scan(&productID) != nil || productID <= 0 {
			_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, name, product)
		}
	}
	for _, opID := range opIDs {
		_, _ = db.Exec(`INSERT IGNORE INTO operator_websites (operator_id, website_id) VALUES (?,?)`, opID, websiteID)
	}
}

// SeoGroupBuy extra Semrush/ChatGPT hosts share smrs/cgpt ports; separate buttons + product 5.
func ensureSeoGroupBuyExtraSites(db *sql.DB) {
	type site struct {
		tool   string
		name   string
		domain string
		owner  string
		slug   string
	}
	sites := []site{
		{"Semrush", "SeoGroupBuy Semrush 2", "smrs2.seogbtools.com", "smrs.seogbtools.com", "sgbsmrs2"},
		{"Semrush", "SeoGroupBuy Semrush 3", "smrs3.seogbtools.com", "smrs.seogbtools.com", "sgbsmrs3"},
		{"Semrush", "SeoGroupBuy Semrush 4", "smrs4.seogbtools.com", "smrs.seogbtools.com", "sgbsmrs4"},
		{"Semrush", "SeoGroupBuy Semrush 5", "smrs5.seogbtools.com", "smrs.seogbtools.com", "sgbsmrs5"},
		{"ChatGPT", "SeoGroupBuy ChatGPT 2", "cgpt2.seogbtools.com", "cgpt.seogbtools.com", "sgbcgpt2"},
		{"ChatGPT", "SeoGroupBuy ChatGPT 3", "cgpt3.seogbtools.com", "cgpt.seogbtools.com", "sgbcgpt3"},
	}
	var opID int64
	if db.QueryRow(`SELECT id FROM operators WHERE username=?`, "SeoGroupBuy").Scan(&opID) != nil || opID <= 0 {
		log.Printf("SeoGroupBuy reseller is missing; extra websites were not assigned")
		return
	}
	var destIDs []int
	rows, err := db.Query(`SELECT id FROM telegram_destinations WHERE reseller_id=? AND enabled=1`, opID)
	if err == nil {
		for rows.Next() {
			var id int
			if rows.Scan(&id) == nil {
				destIDs = append(destIDs, id)
			}
		}
		rows.Close()
	}
	for _, site := range sites {
		var toolID int64
		if db.QueryRow(`SELECT id FROM tools WHERE name=?`, site.tool).Scan(&toolID) != nil || toolID <= 0 {
			log.Printf("SeoGroupBuy %s: tool row missing", site.tool)
			continue
		}
		var websiteID int64
		var currentSlug string
		err := db.QueryRow(`SELECT id, COALESCE(access_slug, '') FROM websites WHERE lower(trim(domain))=lower(trim(?))`, site.domain).Scan(&websiteID, &currentSlug)
		if err != nil {
			limits := "{}"
			sessionMinutes := 30
			_ = db.QueryRow(`SELECT COALESCE(default_limits_json, '{}'), COALESCE(session_duration, 30) FROM websites WHERE lower(trim(domain))=lower(trim(?))`, site.owner).Scan(&limits, &sessionMinutes)
			if strings.TrimSpace(limits) == "" {
				limits = "{}"
			}
			if sessionMinutes < 1 {
				sessionMinutes = 30
			}
			var taken int
			if db.QueryRow(`SELECT id FROM websites WHERE lower(access_slug)=?`, site.slug).Scan(&taken) == nil {
				log.Printf("SeoGroupBuy %s: button name %s is already used by website %d", site.name, site.slug, taken)
				continue
			}
			res, insErr := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, access_slug)
				VALUES (?,?,?,?,?,?,1,?)`, toolID, site.name, site.domain, "secret_"+strings.ReplaceAll(site.domain, ".", "_"), sessionMinutes, limits, site.slug)
			if insErr != nil {
				log.Printf("SeoGroupBuy website %s: %v", site.domain, insErr)
				continue
			}
			websiteID, _ = res.LastInsertId()
			_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, site.name, `["5"]`)
			log.Printf("added %s website %d at %s", site.name, websiteID, site.domain)
		} else if strings.TrimSpace(currentSlug) == "" {
			var taken int
			if db.QueryRow(`SELECT id FROM websites WHERE lower(access_slug)=? AND id<>?`, site.slug, websiteID).Scan(&taken) != nil {
				_, _ = db.Exec(`UPDATE websites SET access_slug=? WHERE id=?`, site.slug, websiteID)
			}
		}
		_, _ = db.Exec(`INSERT IGNORE INTO operator_websites (operator_id, website_id) VALUES (?,?)`, opID, websiteID)
		var productCount int
		_ = db.QueryRow(`SELECT COUNT(*) FROM products WHERE website_id=?`, websiteID).Scan(&productCount)
		if productCount == 0 {
			_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, site.name, `["5"]`)
		}
		if len(destIDs) > 0 {
			attachRoute(db, int(websiteID), destIDs)
		}
	}
}

// AmzPremiumSoftware uses the same tool ports as upays.in, on amzpremiumsoftware.com.
func ensureAmzPremiumSoftwareSites(db *sql.DB) {
	type site struct {
		tool   string
		name   string
		domain string
		owner  string
		slug   string
	}
	sites := []site{
		{"ChatGPT", "AmzPremium ChatGPT", "cht.amzpremiumsoftware.com", "cgpt.upays.in", "amzcgpt"},
		{"Claude AI", "AmzPremium Claude", "cld.amzpremiumsoftware.com", "clud.upays.in", "amzclud"},
		{"Jungle Scout", "AmzPremium Jungle Scout", "jngl.amzpremiumsoftware.com", "jngl.upays.in", "amzjngl"},
		{"eRank", "AmzPremium eRank", "ernk.amzpremiumsoftware.com", "ernk.upays.in", "amzernk"},
		{"SellerAmp", "AmzPremium SellerAmp", "seller.amzpremiumsoftware.com", "sllr.upays.in", "amzsllr"},
		{"Helium Learning", "AmzPremium Helium Learning", "hlearn.amzpremiumsoftware.com", "hlml.upays.in", "amzhlml"},
		{"Zik Analytics", "AmzPremium Zik Analytics", "zik.amzpremiumsoftware.com", "zknl.upays.in", "amzzik"},
		{"EHunt", "AmzPremium EHunt", "eht.amzpremiumsoftware.com", "eht.upays.in", "amzeht"},
	}
	var opID int64
	if db.QueryRow(`SELECT id FROM operators WHERE username=?`, "AmzPremiumToolz").Scan(&opID) != nil || opID <= 0 {
		log.Printf("AmzPremiumToolz reseller is missing; websites were not assigned")
		return
	}
	var destIDs []int
	rows, err := db.Query(`SELECT id FROM telegram_destinations WHERE reseller_id=? AND enabled=1`, opID)
	if err == nil {
		for rows.Next() {
			var id int
			if rows.Scan(&id) == nil {
				destIDs = append(destIDs, id)
			}
		}
		rows.Close()
	}
	for _, site := range sites {
		var toolID int64
		if db.QueryRow(`SELECT id FROM tools WHERE name=?`, site.tool).Scan(&toolID) != nil || toolID <= 0 {
			log.Printf("AmzPremium %s: tool row missing", site.tool)
			continue
		}
		var websiteID int64
		var currentSlug string
		err := db.QueryRow(`SELECT id, COALESCE(access_slug, '') FROM websites WHERE lower(trim(domain))=lower(trim(?))`, site.domain).Scan(&websiteID, &currentSlug)
		if err != nil {
			limits := "{}"
			sessionMinutes := 30
			_ = db.QueryRow(`SELECT COALESCE(default_limits_json, '{}'), COALESCE(session_duration, 30) FROM websites WHERE lower(trim(domain))=lower(trim(?))`, site.owner).Scan(&limits, &sessionMinutes)
			if strings.TrimSpace(limits) == "" {
				limits = "{}"
			}
			if sessionMinutes < 1 {
				sessionMinutes = 30
			}
			var taken int
			if db.QueryRow(`SELECT id FROM websites WHERE lower(access_slug)=?`, site.slug).Scan(&taken) == nil {
				log.Printf("AmzPremium %s: button name %s is already used by website %d", site.name, site.slug, taken)
				continue
			}
			res, insErr := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, access_slug)
				VALUES (?,?,?,?,?,?,1,?)`, toolID, site.name, site.domain, "secret_"+strings.ReplaceAll(site.domain, ".", "_"), sessionMinutes, limits, site.slug)
			if insErr != nil {
				log.Printf("AmzPremium website %s: %v", site.domain, insErr)
				continue
			}
			websiteID, _ = res.LastInsertId()
			_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, site.name, `["amzpremium"]`)
			log.Printf("added %s website %d at %s", site.name, websiteID, site.domain)
		} else if strings.TrimSpace(currentSlug) == "" {
			var taken int
			if db.QueryRow(`SELECT id FROM websites WHERE lower(access_slug)=? AND id<>?`, site.slug, websiteID).Scan(&taken) != nil {
				_, _ = db.Exec(`UPDATE websites SET access_slug=? WHERE id=?`, site.slug, websiteID)
			}
		}
		_, _ = db.Exec(`INSERT OR IGNORE INTO operator_websites (operator_id, website_id) VALUES (?,?)`, opID, websiteID)
		_, _ = db.Exec(`INSERT IGNORE INTO operator_websites (operator_id, website_id) VALUES (?,?)`, opID, websiteID)
		if len(destIDs) > 0 {
			attachRoute(db, int(websiteID), destIDs)
		}
	}
	// Keep every *.amzpremiumsoftware.com row (including seller2–10 extras), drop legacy upays assigns.
	_, _ = db.Exec(`DELETE FROM operator_websites
		WHERE operator_id=?
		  AND website_id NOT IN (SELECT id FROM websites WHERE domain LIKE '%.amzpremiumsoftware.com')`, opID)
}

// AmzPremium extra SellerAmp hosts share seller port 5161; separate buttons + product 5.
func ensureAmzPremiumExtraSellerAmp(db *sql.DB) {
	type site struct {
		name   string
		domain string
		slug   string
	}
	const owner = "seller.amzpremiumsoftware.com"
	sites := []site{
		{"AmzPremium SellerAmp 2", "seller2.amzpremiumsoftware.com", "amzsllr2"},
		{"AmzPremium SellerAmp 3", "seller3.amzpremiumsoftware.com", "amzsllr3"},
		{"AmzPremium SellerAmp 4", "seller4.amzpremiumsoftware.com", "amzsllr4"},
		{"AmzPremium SellerAmp 5", "seller5.amzpremiumsoftware.com", "amzsllr5"},
		{"AmzPremium SellerAmp 6", "seller6.amzpremiumsoftware.com", "amzsllr6"},
		{"AmzPremium SellerAmp 7", "seller7.amzpremiumsoftware.com", "amzsllr7"},
		{"AmzPremium SellerAmp 8", "seller8.amzpremiumsoftware.com", "amzsllr8"},
		{"AmzPremium SellerAmp 9", "seller9.amzpremiumsoftware.com", "amzsllr9"},
		{"AmzPremium SellerAmp 10", "seller10.amzpremiumsoftware.com", "amzsllr10"},
	}
	var opID int64
	if db.QueryRow(`SELECT id FROM operators WHERE username=?`, "AmzPremiumToolz").Scan(&opID) != nil || opID <= 0 {
		log.Printf("AmzPremiumToolz reseller is missing; extra SellerAmp websites were not assigned")
		return
	}
	var toolID int64
	if db.QueryRow(`SELECT id FROM tools WHERE name=?`, "SellerAmp").Scan(&toolID) != nil || toolID <= 0 {
		log.Printf("AmzPremium SellerAmp: tool row missing")
		return
	}
	var destIDs []int
	rows, err := db.Query(`SELECT id FROM telegram_destinations WHERE reseller_id=? AND enabled=1`, opID)
	if err == nil {
		for rows.Next() {
			var id int
			if rows.Scan(&id) == nil {
				destIDs = append(destIDs, id)
			}
		}
		rows.Close()
	}
	limits := "{}"
	sessionMinutes := 30
	_ = db.QueryRow(`SELECT COALESCE(default_limits_json, '{}'), COALESCE(session_duration, 30) FROM websites WHERE lower(trim(domain))=lower(trim(?))`, owner).Scan(&limits, &sessionMinutes)
	if strings.TrimSpace(limits) == "" {
		limits = "{}"
	}
	if sessionMinutes < 1 {
		sessionMinutes = 30
	}
	for _, site := range sites {
		var websiteID int64
		var currentSlug string
		err := db.QueryRow(`SELECT id, COALESCE(access_slug, '') FROM websites WHERE lower(trim(domain))=lower(trim(?))`, site.domain).Scan(&websiteID, &currentSlug)
		if err != nil {
			var taken int
			if db.QueryRow(`SELECT id FROM websites WHERE lower(access_slug)=?`, site.slug).Scan(&taken) == nil {
				log.Printf("AmzPremium %s: button name %s is already used by website %d", site.name, site.slug, taken)
				continue
			}
			res, insErr := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, access_slug)
				VALUES (?,?,?,?,?,?,1,?)`, toolID, site.name, site.domain, "secret_"+strings.ReplaceAll(site.domain, ".", "_"), sessionMinutes, limits, site.slug)
			if insErr != nil {
				log.Printf("AmzPremium website %s: %v", site.domain, insErr)
				continue
			}
			websiteID, _ = res.LastInsertId()
			_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, site.name, `["5"]`)
			log.Printf("added %s website %d at %s", site.name, websiteID, site.domain)
		} else if strings.TrimSpace(currentSlug) == "" {
			var taken int
			if db.QueryRow(`SELECT id FROM websites WHERE lower(access_slug)=? AND id<>?`, site.slug, websiteID).Scan(&taken) != nil {
				_, _ = db.Exec(`UPDATE websites SET access_slug=? WHERE id=?`, site.slug, websiteID)
			}
		}
		_, _ = db.Exec(`INSERT IGNORE INTO operator_websites (operator_id, website_id) VALUES (?,?)`, opID, websiteID)
		var productCount int
		_ = db.QueryRow(`SELECT COUNT(*) FROM products WHERE website_id=?`, websiteID).Scan(&productCount)
		if productCount == 0 {
			_, _ = db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) VALUES (?,?,?)`, websiteID, site.name, `["5"]`)
		}
		if len(destIDs) > 0 {
			attachRoute(db, int(websiteID), destIDs)
		}
	}
}

func placeholders(n int) string {
	if n < 1 {
		return "NULL"
	}
	return strings.TrimRight(strings.Repeat("?,", n), ",")
}

func intsToAny(ids []int) []any {
	out := make([]any, len(ids))
	for i, id := range ids {
		out[i] = id
	}
	return out
}

func attachRoute(db *sql.DB, websiteID int, destIDs []int) {
	var routeID int64
	err := db.QueryRow(`SELECT id FROM telegram_routes WHERE website_id=?`, websiteID).Scan(&routeID)
	if err != nil {
		res, insErr := db.Exec(`INSERT INTO telegram_routes (website_id, events_json) VALUES (?,?)`, websiteID, `["logout","spam"]`)
		if insErr != nil {
			return
		}
		routeID, _ = res.LastInsertId()
	}
	for _, destID := range destIDs {
		_, _ = db.Exec(`INSERT IGNORE INTO telegram_route_chats (route_id, destination_id) VALUES (?,?)`, routeID, destID)
	}
}

// ensureAhrefsCacheTool adds the "Ahrefs with cache" tool once, with the owner's first website neref.upays.in.
// Reseller websites are added in the panel. The old "Ahrefs" tool and its websites are not touched.
// No product is mapped here: nobody can open the site until the owner maps one and allows it on the Access page.
func ensureAhrefsCacheTool(db *sql.DB) {
	var toolID int64
	if db.QueryRow(`SELECT id FROM tools WHERE name=?`, ahrefsCacheToolName).Scan(&toolID) != nil {
		enc, _ := json.Marshal(ahrefsCacheLimits)
		res, err := db.Exec(`INSERT INTO tools (name, category, limits_json) VALUES (?,?,?)`, ahrefsCacheToolName, "seo", string(enc))
		if err != nil {
			log.Printf("ahrefs cache tool: %v", err)
			return
		}
		toolID, _ = res.LastInsertId()
	}
	var n int
	if db.QueryRow(`SELECT COUNT(*) FROM websites WHERE tool_id=? OR lower(trim(domain))=?`, toolID, "neref.upays.in").Scan(&n) != nil || n > 0 {
		return
	}
	defaults, _ := json.Marshal(map[string]int{"credits": 100, "exports": 20, "exports_daily": 10000})
	if _, err := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, access_slug)
		VALUES (?,?,?,?,30,?,1,?)`, toolID, ahrefsCacheToolName, "neref.upays.in", newSiteKey(), string(defaults), "neref"); err != nil {
		log.Printf("ahrefs cache website: %v", err)
	}
}
