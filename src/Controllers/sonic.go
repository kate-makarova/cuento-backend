package Controllers

import (
	"cuento-backend/src/Entities"
	"cuento-backend/src/Logging"
	"cuento-backend/src/Middlewares"
	"cuento-backend/src/Services"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/expectedsh/go-sonic/sonic"
	"github.com/gin-gonic/gin"
)

type SonicCursorItem struct {
	Bucket                string     `json:"bucket"`
	LastId                *int64     `json:"last_id"`
	DateIngested          *time.Time `json:"date_ingested"`
	DateIngestedLocalized *string    `json:"date_ingested_localized,omitempty"`
	CurrentMaxId          int64      `json:"current_max_id"`
}

var allBuckets = Services.AllSonicBuckets

// entityBuckets maps bucket name to the entity base table name for flattened ingestion.
var entityBuckets = Services.EntityBuckets

func GetSonicBuckets(c *gin.Context) {
	c.JSON(http.StatusOK, allBuckets)
}

func GetSonicCursors(c *gin.Context, db *sql.DB) {
	rows, err := db.Query("SELECT bucket, last_id, date_ingested FROM sonic_ingest_cursor")
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to fetch cursors: "+err.Error())
		c.Abort()
		return
	}
	defer rows.Close()

	cursorMap := make(map[string]*SonicCursorItem)
	for rows.Next() {
		var item SonicCursorItem
		if err := rows.Scan(&item.Bucket, &item.LastId, &item.DateIngested); err == nil {
			cursorMap[item.Bucket] = &item
		}
	}

	result := make([]SonicCursorItem, 0, len(allBuckets))
	for _, bucket := range allBuckets {
		item := SonicCursorItem{Bucket: bucket}
		if existing, ok := cursorMap[bucket]; ok {
			item.LastId = existing.LastId
			item.DateIngested = existing.DateIngested
			if existing.DateIngested != nil {
				s := Services.LocalizeTime(c, *existing.DateIngested)
				item.DateIngestedLocalized = &s
			}
		}
		item.CurrentMaxId = getBucketMaxId(bucket, db)
		result = append(result, item)
	}

	c.JSON(http.StatusOK, result)
}

func CatchUpSonicBucket(c *gin.Context, db *sql.DB) {
	bucket, ok := sonicAdminBucket(c)
	if !ok {
		return
	}

	var fromId int64
	if err := db.QueryRow("SELECT last_id FROM sonic_ingest_cursor WHERE bucket = ?", bucket).Scan(&fromId); err != nil {
		Services.LogDBError(db, "querying sonic_ingest_cursor", err)
	}

	runSonicIngest(c, bucket, fromId, db)
}

// RebuildSonicBucket empties a bucket in Sonic, forgets its cursor and ingests it again from the start.
func RebuildSonicBucket(c *gin.Context, db *sql.DB) {
	bucket, ok := sonicAdminBucket(c)
	if !ok {
		return
	}

	if err := Services.SonicFlushBucket(Services.SiteFor(db).SonicCollection, bucket); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to flush bucket: "+err.Error())
		c.Abort()
		return
	}
	if _, err := db.Exec("DELETE FROM sonic_ingest_cursor WHERE bucket = ?", bucket); err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, "Failed to reset cursor: "+err.Error())
		c.Abort()
		return
	}

	runSonicIngest(c, bucket, 0, db)
}

// sonicAdminBucket validates the :bucket parameter and that Sonic is reachable.
// On failure it writes the error response and returns false.
func sonicAdminBucket(c *gin.Context) (string, bool) {
	bucket := c.Param("bucket")
	if !isKnownBucket(bucket) {
		Middlewares.Fail(c, http.StatusBadRequest, "Unknown bucket: "+bucket)
		c.Abort()
		return "", false
	}
	if !Services.SonicAvailable() {
		Middlewares.Fail(c, http.StatusServiceUnavailable, "Search is unavailable")
		c.Abort()
		return "", false
	}
	return bucket, true
}

// runSonicIngest pushes every row of the bucket after fromId, saves the cursor and writes the response.
func runSonicIngest(c *gin.Context, bucket string, fromId int64, db *sql.DB) {
	session, err := Services.OpenSonicIngestSession(Services.SiteFor(db).SonicCollection, bucket)
	if err != nil {
		Middlewares.Fail(c, http.StatusServiceUnavailable, "Failed to connect to Sonic: "+err.Error())
		c.Abort()
		return
	}
	defer session.Close()

	var lastId int64
	var count int
	if entityName, isEntity := entityBuckets[bucket]; isEntity {
		lastId, count, err = ingestFlattenedBucket(session, entityName, fromId, db)
	} else {
		lastId, count, err = ingestPostBucket(session, bucket, fromId, db)
	}
	if err != nil {
		Middlewares.Fail(c, http.StatusInternalServerError, err.Error())
		c.Abort()
		return
	}

	if count > 0 {
		_, err := db.Exec(
			`INSERT INTO sonic_ingest_cursor (bucket, last_id, date_ingested) VALUES (?, ?, ?)
			 ON DUPLICATE KEY UPDATE last_id = VALUES(last_id), date_ingested = VALUES(date_ingested)`,
			bucket, lastId, time.Now(),
		)
		if err != nil {
			Middlewares.Fail(c, http.StatusInternalServerError, "Failed to update cursor: "+err.Error())
			c.Abort()
			return
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"bucket":   bucket,
		"ingested": count,
		"last_id":  lastId,
	})
}

// ingestPostBucket handles posts buckets: queries (id, content) and pushes each post.
func ingestPostBucket(session *Services.SonicIngestSession, bucket string, fromId int64, db *sql.DB) (lastId int64, count int, err error) {
	rows, err := fetchPostRows(bucket, fromId, db)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to fetch posts: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id int64
		var text string
		if err := rows.Scan(&id, &text); err != nil {
			continue
		}
		if err := session.Push(strconv.FormatInt(id, 10), text); err != nil {
			return lastId, count, fmt.Errorf("failed to push post %d to Sonic: %w", id, err)
		}
		if id > lastId {
			lastId = id
		}
		count++
	}
	return lastId, count, nil
}

// ingestFlattenedBucket handles entity buckets: reads all columns dynamically from the
// base+flattened join and builds a text document from every non-null value.
func ingestFlattenedBucket(session *Services.SonicIngestSession, entityName string, fromId int64, db *sql.DB) (lastId int64, count int, err error) {
	query := fmt.Sprintf(
		`SELECT b.*, f.* FROM %s_base b
		 LEFT JOIN %s_flattened f ON b.id = f.entity_id
		 JOIN topics t ON b.topic_id = t.id
		 WHERE b.id > ? AND t.status != ? ORDER BY b.id ASC`,
		entityName, entityName,
	)
	rows, err := db.Query(query, fromId, Entities.DeletedTopic)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to fetch %s entities: %w", entityName, err)
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return 0, 0, fmt.Errorf("failed to read columns: %w", err)
	}

	for rows.Next() {
		id, doc, err := scanFlattenedRow(rows, cols)
		if err != nil {
			continue
		}
		if doc == "" {
			continue
		}
		if err := session.Push(strconv.FormatInt(id, 10), doc); err != nil {
			return lastId, count, fmt.Errorf("failed to push %s %d to Sonic: %w", entityName, id, err)
		}
		if id > lastId {
			lastId = id
		}
		count++
	}
	return lastId, count, nil
}

// scanFlattenedRow scans a row into a map and returns the entity id and a space-joined
// text document built from all non-null column values (entity_id is skipped as a duplicate of id).
func scanFlattenedRow(rows *sql.Rows, cols []string) (int64, string, error) {
	vals := make([]interface{}, len(cols))
	ptrs := make([]interface{}, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	if err := rows.Scan(ptrs...); err != nil {
		return 0, "", err
	}

	var id int64
	var parts []string

	for i, col := range cols {
		raw := vals[i]
		if raw == nil {
			continue
		}

		// Convert value to string
		var s string
		switch v := raw.(type) {
		case []byte:
			s = string(v)
		case string:
			s = v
		case int64:
			s = strconv.FormatInt(v, 10)
		default:
			s = fmt.Sprintf("%v", v)
		}

		if col == "id" {
			// Parse entity id from the base table's first id column
			if id == 0 {
				id, _ = strconv.ParseInt(s, 10, 64)
			}
			continue
		}
		if col == "entity_id" {
			// Duplicate of id from the flattened table — skip
			continue
		}

		s = strings.TrimSpace(s)
		if s != "" {
			parts = append(parts, s)
		}
	}

	return id, strings.Join(parts, " "), nil
}

func fetchPostRows(bucket string, fromId int64, db *sql.DB) (*sql.Rows, error) {
	topicType, ok := postBucketTopicType(bucket)
	if !ok {
		return nil, fmt.Errorf("unknown post bucket: %s", bucket)
	}
	return db.Query(
		`SELECT p.id, p.content FROM posts p
		 JOIN topics t ON p.topic_id = t.id
		 WHERE t.type = ? AND COALESCE(p.is_deleted, 0) != 1 AND t.status != ? AND p.id > ?
		 ORDER BY p.id ASC`,
		topicType, Entities.DeletedTopic, fromId,
	)
}

func postBucketTopicType(bucket string) (Entities.TopicType, bool) {
	switch bucket {
	case Services.SonicBucketGamePosts:
		return Entities.EpisodeTopic, true
	case Services.SonicBucketGeneralPosts:
		return Entities.GeneralTopic, true
	case Services.SonicBucketLorePosts:
		return Entities.LoreTopic, true
	}
	return 0, false
}

func getBucketMaxId(bucket string, db *sql.DB) int64 {
	var maxId int64
	switch bucket {
	case Services.SonicBucketGamePosts:
		if err := db.QueryRow(`SELECT COALESCE(MAX(p.id), 0) FROM posts p JOIN topics t ON p.topic_id = t.id WHERE t.type = ? AND COALESCE(p.is_deleted, 0) != 1`, Entities.EpisodeTopic).Scan(&maxId); err != nil {
			Services.LogDBError(db, "querying posts", err)
		}
	case Services.SonicBucketGeneralPosts:
		if err := db.QueryRow(`SELECT COALESCE(MAX(p.id), 0) FROM posts p JOIN topics t ON p.topic_id = t.id WHERE t.type = ? AND COALESCE(p.is_deleted, 0) != 1`, Entities.GeneralTopic).Scan(&maxId); err != nil {
			Services.LogDBError(db, "querying posts", err)
		}
	case Services.SonicBucketLorePosts:
		if err := db.QueryRow(`SELECT COALESCE(MAX(p.id), 0) FROM posts p JOIN topics t ON p.topic_id = t.id WHERE t.type = ? AND COALESCE(p.is_deleted, 0) != 1`, Entities.LoreTopic).Scan(&maxId); err != nil {
			Services.LogDBError(db, "querying posts", err)
		}
	case Services.SonicBucketCharacters:
		if err := db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM character_base`).Scan(&maxId); err != nil {
			Services.LogDBError(db, "querying character_base", err)
		}
	case Services.SonicBucketWantedPosts:
		if err := db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM wanted_character_base`).Scan(&maxId); err != nil {
			Services.LogDBError(db, "querying wanted_character_base", err)
		}
	case Services.SonicBucketEpisodes:
		if err := db.QueryRow(`SELECT COALESCE(MAX(id), 0) FROM episode_base`).Scan(&maxId); err != nil {
			Services.LogDBError(db, "querying episode_base", err)
		}
	}
	return maxId
}

type searchResultMeta struct {
	id         string
	subforumID int
	authorID   int
}

type SearchResultItem struct {
	ID      string `json:"id"`
	Snippet string `json:"snippet"`
	TopicID *int64 `json:"topic_id,omitempty"`
}

// parseSearchParams extracts and validates shared search parameters from the request.
// Returns term, buckets, filterSubforum, filterAuthor, visibleSet, and any error.
func parseSearchParams(c *gin.Context, db *sql.DB) (term string, buckets []string, filterSubforum, filterAuthor int, visibleSet map[int]bool, ok bool) {
	term = strings.TrimSpace(c.Query("q"))
	if term == "" {
		Middlewares.Fail(c, http.StatusBadRequest, "Missing search query")
		c.Abort()
		return
	}

	if raw := c.Query("buckets"); raw != "" {
		for _, b := range strings.Split(raw, ",") {
			b = strings.TrimSpace(b)
			if isKnownBucket(b) {
				buckets = append(buckets, b)
			}
		}
		if len(buckets) == 0 {
			Middlewares.Fail(c, http.StatusBadRequest, "No valid buckets specified")
			c.Abort()
			return
		}
	} else {
		buckets = append([]string{}, allBuckets...)
	}

	filterSubforum, _ = strconv.Atoi(c.Query("subforum_id"))
	filterAuthor, _ = strconv.Atoi(c.Query("user_id"))

	userID := Services.GetUserIdFromContext(c)
	visibleSubforums, _ := Services.GetVisibleSubforums(userID, "subforum_read", db)
	visibleSet = make(map[int]bool, len(visibleSubforums))
	for _, id := range visibleSubforums {
		visibleSet[id] = true
	}

	ok = true
	return
}

// sonicChunkSize is how many IDs one Sonic query asks for while walking results.
// It must not exceed query_limit_maximum in sonic.cfg.
const sonicChunkSize = 1000

type sonicFetch func(limit, offset int) ([]string, error)
type visibleFilter func(ids []string) ([]string, error)

// walkVisibleResults pages through Sonic results in chunks, filters each chunk and calls visit
// for every visible ID in Sonic's order until visit returns false or the results run out.
func walkVisibleResults(fetch sonicFetch, filter visibleFilter, visit func(id string) bool) error {
	for offset := 0; ; offset += sonicChunkSize {
		ids, err := fetch(sonicChunkSize, offset)
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		visible, err := filter(ids)
		if err != nil {
			return err
		}
		for _, id := range visible {
			if !visit(id) {
				return nil
			}
		}
		if len(ids) < sonicChunkSize {
			return nil
		}
	}
}

func countVisibleResults(fetch sonicFetch, filter visibleFilter) (int, error) {
	count := 0
	err := walkVisibleResults(fetch, filter, func(string) bool {
		count++
		return true
	})
	return count, err
}

// visibleResultsPage skips the first skip visible IDs and returns up to want of the following ones.
func visibleResultsPage(fetch sonicFetch, filter visibleFilter, skip, want int) ([]string, error) {
	page := make([]string, 0, want)
	seen := 0
	err := walkVisibleResults(fetch, filter, func(id string) bool {
		seen++
		if seen > skip {
			page = append(page, id)
		}
		return len(page) < want
	})
	return page, err
}

func sonicFetcher(bucket, term string, db *sql.DB) sonicFetch {
	collection := Services.SiteFor(db).SonicCollection
	return func(limit, offset int) ([]string, error) {
		return Services.SonicQuery(collection, bucket, term, limit, offset, sonic.LangAutoDetect)
	}
}

func searchVisibilityFilter(bucket string, filterSubforum, filterAuthor int, visibleSet map[int]bool, db *sql.DB) visibleFilter {
	return func(ids []string) ([]string, error) {
		return VisibleSearchIDs(bucket, ids, filterSubforum, filterAuthor, visibleSet, db)
	}
}

// VisibleSearchIDs looks up the subforum and author of Sonic hits in one query and keeps, in
// their original order, those in visible subforums that match the optional filters (0 = none).
func VisibleSearchIDs(bucket string, ids []string, filterSubforum, filterAuthor int, visibleSet map[int]bool, db *sql.DB) ([]string, error) {
	metas, err := fetchSearchMeta(bucket, ids, db)
	if err != nil {
		return nil, err
	}
	return filterVisibleMetas(ids, metas, filterSubforum, filterAuthor, visibleSet), nil
}

// filterVisibleMetas keeps the IDs whose subforum is visible and that match the optional
// subforum and author filters (0 = no filter), in the order of ids.
func filterVisibleMetas(ids []string, metas []searchResultMeta, filterSubforum, filterAuthor int, visibleSet map[int]bool) []string {
	allowed := make(map[string]bool, len(metas))
	for _, m := range metas {
		if !visibleSet[m.subforumID] {
			continue
		}
		if filterSubforum != 0 && m.subforumID != filterSubforum {
			continue
		}
		if filterAuthor != 0 && m.authorID != filterAuthor {
			continue
		}
		allowed[m.id] = true
	}
	filtered := make([]string, 0, len(allowed))
	for _, id := range ids {
		if allowed[id] {
			filtered = append(filtered, id)
		}
	}
	return filtered
}

func Search(c *gin.Context, db *sql.DB) {
	term, buckets, filterSubforum, filterAuthor, visibleSet, ok := parseSearchParams(c, db)
	if !ok {
		return
	}

	const limit = 20
	page := 1
	if p, err := strconv.Atoi(c.Query("page")); err == nil && p > 1 {
		page = p
	}
	skip := (page - 1) * limit

	results := make(map[string][]SearchResultItem, len(buckets))
	for _, bucket := range buckets {
		filter := searchVisibilityFilter(bucket, filterSubforum, filterAuthor, visibleSet, db)
		pageIDs, err := visibleResultsPage(sonicFetcher(bucket, term, db), filter, skip, limit)
		if err != nil {
			Logging.Warnf(Services.InstanceOf(db), "search in bucket %s: %v", bucket, err)
		}
		if len(pageIDs) == 0 {
			results[bucket] = []SearchResultItem{}
			continue
		}

		texts, err := fetchSnippetTexts(bucket, pageIDs, db)
		if err != nil {
			results[bucket] = []SearchResultItem{}
			continue
		}

		items := make([]SearchResultItem, 0, len(pageIDs))
		for _, id := range pageIDs {
			t, ok := texts[id]
			if !ok {
				continue
			}
			items = append(items, SearchResultItem{
				ID:      id,
				Snippet: buildSnippet(t.text, term),
				TopicID: t.topicID,
			})
		}
		results[bucket] = items
	}

	c.JSON(http.StatusOK, results)
}

func SearchCount(c *gin.Context, db *sql.DB) {
	term, buckets, filterSubforum, filterAuthor, visibleSet, ok := parseSearchParams(c, db)
	if !ok {
		return
	}

	counts := make(map[string]int, len(buckets))
	for _, bucket := range buckets {
		filter := searchVisibilityFilter(bucket, filterSubforum, filterAuthor, visibleSet, db)
		count, err := countVisibleResults(sonicFetcher(bucket, term, db), filter)
		if err != nil {
			Logging.Warnf(Services.InstanceOf(db), "counting search results in bucket %s: %v", bucket, err)
		}
		counts[bucket] = count
	}

	c.JSON(http.StatusOK, counts)
}

type snippetText struct {
	text    string
	topicID *int64
}

// fetchSnippetTexts fetches the source text (and topic_id for posts) for the given IDs.
func fetchSnippetTexts(bucket string, ids []string, db *sql.DB) (map[string]snippetText, error) {
	placeholders := strings.Repeat("?,", len(ids)-1) + "?"
	args := make([]interface{}, len(ids))
	for i, id := range ids {
		args[i] = id
	}

	result := make(map[string]snippetText, len(ids))

	switch bucket {
	case Services.SonicBucketGamePosts, Services.SonicBucketGeneralPosts, Services.SonicBucketLorePosts:
		rows, err := db.Query(fmt.Sprintf(`SELECT id, content, topic_id FROM posts WHERE id IN (%s)`, placeholders), args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var id, topicID int64
			var content string
			if err := rows.Scan(&id, &content, &topicID); err != nil {
				continue
			}
			result[strconv.FormatInt(id, 10)] = snippetText{text: content, topicID: &topicID}
		}

	default:
		// Entity buckets: rebuild document from base+flattened join
		entityName, ok := entityBuckets[bucket]
		if !ok {
			return nil, fmt.Errorf("unknown bucket: %s", bucket)
		}
		rows, err := db.Query(
			fmt.Sprintf(`SELECT b.*, f.* FROM %s_base b LEFT JOIN %s_flattened f ON b.id = f.entity_id WHERE b.id IN (%s)`, entityName, entityName, placeholders),
			args...,
		)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			id, doc, err := scanFlattenedRow(rows, cols)
			if err != nil {
				continue
			}
			result[strconv.FormatInt(id, 10)] = snippetText{text: doc}
		}
	}

	return result, nil
}

// buildSnippet finds the search term in text and returns up to 50 runes on each side,
// wrapping the match in <strong> and adding ellipsis where the text is truncated.
func buildSnippet(text, term string) string {
	runes := []rune(text)
	termRunes := []rune(term)
	lowerText := []rune(strings.ToLower(text))
	lowerTerm := []rune(strings.ToLower(term))

	// Find first occurrence of term (case-insensitive)
	idx := -1
outer:
	for i := 0; i <= len(lowerText)-len(lowerTerm); i++ {
		for j, tr := range lowerTerm {
			if lowerText[i+j] != tr {
				continue outer
			}
		}
		idx = i
		break
	}

	// Term not found (stemmed/fuzzy match) — return opening of text
	if idx == -1 {
		if len(runes) <= 100 {
			return string(runes)
		}
		return string(runes[:100]) + "…"
	}

	start := idx - 50
	end := idx + len(termRunes) + 50

	prefix, suffix := "…", "…"
	if start <= 0 {
		start = 0
		prefix = ""
	}
	if end >= len(runes) {
		end = len(runes)
		suffix = ""
	}

	return prefix +
		string(runes[start:idx]) +
		"<strong>" + string(runes[idx:idx+len(termRunes)]) + "</strong>" +
		string(runes[idx+len(termRunes):end]) +
		suffix
}

// fetchSearchMeta retrieves subforum and author metadata for a list of Sonic result IDs.
func fetchSearchMeta(bucket string, ids []string, db *sql.DB) ([]searchResultMeta, error) {
	placeholders := strings.Repeat("?,", len(ids)-1) + "?"
	args := make([]interface{}, len(ids))
	for i, id := range ids {
		args[i] = id
	}

	var query string
	var hasAuthor bool

	switch bucket {
	case Services.SonicBucketGamePosts, Services.SonicBucketGeneralPosts, Services.SonicBucketLorePosts:
		query = fmt.Sprintf(`SELECT p.id, t.subforum_id, p.author_user_id FROM posts p JOIN topics t ON p.topic_id = t.id WHERE p.id IN (%s)`, placeholders)
		hasAuthor = true
	case Services.SonicBucketCharacters:
		query = fmt.Sprintf(`SELECT cb.id, t.subforum_id, cb.user_id FROM character_base cb JOIN topics t ON cb.topic_id = t.id WHERE cb.id IN (%s)`, placeholders)
		hasAuthor = true
	case Services.SonicBucketWantedPosts:
		query = fmt.Sprintf(`SELECT wc.id, t.subforum_id, wc.author_user_id FROM wanted_character_base wc JOIN topics t ON wc.topic_id = t.id WHERE wc.id IN (%s)`, placeholders)
		hasAuthor = true
	case Services.SonicBucketEpisodes:
		query = fmt.Sprintf(`SELECT eb.id, t.subforum_id, 0 FROM episode_base eb JOIN topics t ON eb.topic_id = t.id WHERE eb.id IN (%s)`, placeholders)
		hasAuthor = false
	default:
		return nil, fmt.Errorf("unknown bucket: %s", bucket)
	}

	rows, err := db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var metas []searchResultMeta
	for rows.Next() {
		var rawID int64
		var m searchResultMeta
		if hasAuthor {
			if err := rows.Scan(&rawID, &m.subforumID, &m.authorID); err != nil {
				continue
			}
		} else {
			var dummy int
			if err := rows.Scan(&rawID, &m.subforumID, &dummy); err != nil {
				continue
			}
		}
		m.id = strconv.FormatInt(rawID, 10)
		metas = append(metas, m)
	}
	return metas, nil
}

func isKnownBucket(bucket string) bool {
	for _, b := range allBuckets {
		if b == bucket {
			return true
		}
	}
	return false
}
