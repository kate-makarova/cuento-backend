package Services

import (
	"context"
	"cuento-backend/config"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"cuento-backend/src/Logging"
	openai "github.com/openai/openai-go"
	"github.com/openai/openai-go/option"
	"github.com/qdrant/go-client/qdrant"
)

// OpenAIBaseURLs maps OpenAI-compatible provider names to their base URLs.
// Empty string means use the default OpenAI endpoint.
var OpenAIBaseURLs = map[string]string{
	"openai":   "",
	"deepseek": "https://api.deepseek.com/v1",
	"groq":     "https://api.groq.com/openai/v1",
	"mistral":  "https://api.mistral.ai/v1",
}

// defaultEmbedModels maps provider names to their default embedding model.
var defaultEmbedModels = map[string]string{
	"openai":   "text-embedding-3-small",
	"deepseek": "text-embedding-3-small",
	"mistral":  "mistral-embed",
	"groq":     "nomic-embed-text-v1_5",
}

// defaultEmbedDims maps provider names to the vector dimension their embedding model produces.
var defaultEmbedDims = map[string]uint64{
	"openai":   1536,
	"deepseek": 1536,
	"mistral":  1024,
	"groq":     768,
}

// qdrantClient is the connection to the Qdrant server, shared by all sites. It is opened the
// first time a site has an embedding provider, and never closed. Each site has its own
// collections (Site.QdrantCollection) and its own embedding provider (Site.embedder).
var (
	qdrantClient     atomic.Pointer[qdrant.Client]
	qdrantConnecting sync.Mutex
)

// InitSiteVectorSearch sets up vector search for site from its ai_api_key and ai_name settings:
// it connects to Qdrant if no site has yet, creates the site's collections, and only then turns
// the site's vector search on. It turns it off when the settings no longer allow it. Run it when
// a site starts and after its AI settings change.
func InitSiteVectorSearch(site *Site) {
	emb, err := newEmbedder(site.DB)
	if err != nil {
		site.embedder.Store(nil)
		Logging.Warnf(site.Name, "Qdrant vector search is unavailable: %v", err)
		return
	}
	client, err := connectQdrant()
	if err != nil {
		site.embedder.Store(nil)
		Logging.Warnf(site.Name, "Qdrant vector search is unavailable: %v", err)
		return
	}
	ensureQdrantCollections(client, site, emb.dims)
	site.embedder.Store(emb)
	Logging.Infof(site.Name, "Qdrant vector search is on")
}

// connectQdrant returns the shared Qdrant client, opening it on first use.
func connectQdrant() (*qdrant.Client, error) {
	qdrantConnecting.Lock()
	defer qdrantConnecting.Unlock()
	if client := qdrantClient.Load(); client != nil {
		return client, nil
	}
	cfg := config.LoadQdrantConfig()
	client, err := qdrant.NewClient(&qdrant.Config{
		Host:   cfg.Host,
		Port:   cfg.Port,
		APIKey: cfg.APIKey,
	})
	if err != nil {
		return nil, fmt.Errorf("connecting to Qdrant at %s:%d: %w", cfg.Host, cfg.Port, err)
	}
	qdrantClient.Store(client)
	Logging.Infof("", "Qdrant initialized at %s:%d", cfg.Host, cfg.Port)
	return client, nil
}

var errNoAIKey = errors.New("ai_api_key is not set")

// newEmbedder builds the embedding provider configured in a site's ai_api_key and ai_name
// settings, or explains why there is none.
func newEmbedder(db *sql.DB) (*embedder, error) {
	aiKey, err := GetGlobalSetting("ai_api_key", db)
	if err != nil {
		return nil, fmt.Errorf("reading ai_api_key: %w", err)
	}
	if aiKey == "" {
		return nil, errNoAIKey
	}
	aiName, err := GetGlobalSetting("ai_name", db)
	if err != nil {
		return nil, fmt.Errorf("reading ai_name: %w", err)
	}
	baseURL, supported := OpenAIBaseURLs[aiName]
	if !supported {
		return nil, fmt.Errorf("ai_name=%q does not support OpenAI-compatible embeddings", aiName)
	}
	opts := []option.RequestOption{option.WithAPIKey(aiKey)}
	if baseURL != "" {
		opts = append(opts, option.WithBaseURL(baseURL))
	}
	return &embedder{
		client: openai.NewClient(opts...),
		model:  defaultEmbedModels[aiName],
		dims:   defaultEmbedDims[aiName],
	}, nil
}

// ensureQdrantCollections creates the site's collections, recreating any whose vector size no
// longer matches the site's embedding model.
func ensureQdrantCollections(client *qdrant.Client, site *Site, dims uint64) {
	ctx := context.Background()
	for _, bucket := range AllSonicBuckets {
		name := site.QdrantCollection(bucket)
		exists, err := client.CollectionExists(ctx, name)
		if err != nil {
			Logging.Warnf(site.Name, "could not check Qdrant collection %s: %v", name, err)
			continue
		}
		if exists {
			info, err := client.GetCollectionInfo(ctx, name)
			if err == nil && info.GetConfig().GetParams().GetVectorsConfig().GetParams().GetSize() != dims {
				Logging.Warnf(site.Name, "Qdrant collection %s has wrong dimensions, recreating", name)
				if err := client.DeleteCollection(ctx, name); err != nil {
					Logging.Warnf(site.Name, "could not delete Qdrant collection %s: %v", name, err)
					continue
				}
				exists = false
			}
		}
		if !exists {
			if err := client.CreateCollection(ctx, &qdrant.CreateCollection{
				CollectionName: name,
				VectorsConfig: qdrant.NewVectorsConfig(&qdrant.VectorParams{
					Size:     dims,
					Distance: qdrant.Distance_Cosine,
				}),
			}); err != nil {
				Logging.Warnf(site.Name, "could not create Qdrant collection %s: %v", name, err)
				continue
			}
		}
	}
}

// QdrantAvailable reports whether vector search works for site.
func QdrantAvailable(site *Site) bool {
	return qdrantClient.Load() != nil && site.embedder.Load() != nil
}

// GetQdrantCollectionCounts returns the number of indexed vectors per bucket of site.
func GetQdrantCollectionCounts(site *Site) map[string]uint64 {
	counts := make(map[string]uint64, len(AllSonicBuckets))
	for _, bucket := range AllSonicBuckets {
		info, err := qdrantClient.Load().GetCollectionInfo(context.Background(), site.QdrantCollection(bucket))
		if err != nil {
			counts[bucket] = 0
			continue
		}
		counts[bucket] = info.GetPointsCount()
	}
	return counts
}

func embedText(ctx context.Context, site *Site, text string) ([]float32, error) {
	emb := site.embedder.Load()
	if emb == nil {
		return nil, errors.New("vector search is off for this site")
	}
	resp, err := emb.client.Embeddings.New(ctx, openai.EmbeddingNewParams{
		Model: openai.EmbeddingModel(emb.model),
		Input: openai.EmbeddingNewParamsInputUnion{OfArrayOfStrings: []string{text}},
	})
	if err != nil {
		return nil, err
	}
	if len(resp.Data) == 0 {
		return nil, fmt.Errorf("empty embedding response")
	}
	raw := resp.Data[0].Embedding
	vec := make([]float32, len(raw))
	for i, v := range raw {
		vec[i] = float32(v)
	}
	return vec, nil
}

func QdrantPush(site *Site, bucket, id, text string) error {
	numID, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid id %q: %w", id, err)
	}
	ctx := context.Background()
	vec, err := embedText(ctx, site, text)
	if err != nil {
		return fmt.Errorf("embedding failed for %s/%s: %w", bucket, id, err)
	}
	_, err = qdrantClient.Load().Upsert(ctx, &qdrant.UpsertPoints{
		CollectionName: site.QdrantCollection(bucket),
		Points: []*qdrant.PointStruct{
			{
				Id:      qdrant.NewIDNum(numID),
				Vectors: qdrant.NewVectorsDense(vec),
			},
		},
	})
	return err
}

func QdrantDelete(site *Site, bucket, id string) error {
	numID, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid id %q: %w", id, err)
	}
	_, err = qdrantClient.Load().Delete(context.Background(), &qdrant.DeletePoints{
		CollectionName: site.QdrantCollection(bucket),
		Points:         qdrant.NewPointsSelector(qdrant.NewIDNum(numID)),
	})
	return err
}

func QdrantDeleteBatch(site *Site, bucket string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	pointIDs := make([]*qdrant.PointId, 0, len(ids))
	for _, id := range ids {
		numID, err := strconv.ParseUint(id, 10, 64)
		if err != nil {
			continue
		}
		pointIDs = append(pointIDs, qdrant.NewIDNum(numID))
	}
	if len(pointIDs) == 0 {
		return nil
	}
	_, err := qdrantClient.Load().Delete(context.Background(), &qdrant.DeletePoints{
		CollectionName: site.QdrantCollection(bucket),
		Points:         qdrant.NewPointsSelectorIDs(pointIDs),
	})
	return err
}

func QdrantQuery(site *Site, bucket, query string, limit int) ([]string, error) {
	ctx := context.Background()
	vec, err := embedText(ctx, site, query)
	if err != nil {
		return nil, fmt.Errorf("embedding query failed: %w", err)
	}
	results, err := qdrantClient.Load().Query(ctx, &qdrant.QueryPoints{
		CollectionName: site.QdrantCollection(bucket),
		Query:          qdrant.NewQueryDense(vec),
		Limit:          qdrant.PtrOf(uint64(limit)),
	})
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(results))
	for _, r := range results {
		ids = append(ids, strconv.FormatUint(r.Id.GetNum(), 10))
	}
	return ids, nil
}

func QdrantPushFlattenedEntity(bucket, entityName string, id int64, db *sql.DB) error {
	rows, err := db.Query(
		fmt.Sprintf(`SELECT b.*, f.* FROM %s_base b LEFT JOIN %s_flattened f ON b.id = f.entity_id WHERE b.id = ?`, entityName, entityName),
		id,
	)
	if err != nil {
		return fmt.Errorf("failed to query %s %d: %w", entityName, id, err)
	}
	defer rows.Close()

	cols, err := rows.Columns()
	if err != nil {
		return fmt.Errorf("failed to read columns for %s: %w", entityName, err)
	}

	if !rows.Next() {
		return nil
	}

	entityID, doc, err := scanFlattenedRowForSonic(rows, cols)
	if err != nil || doc == "" {
		return err
	}

	return QdrantPush(SiteFor(db), bucket, strconv.FormatInt(entityID, 10), doc)
}

// QdrantSearchInBucket performs a semantic search via Qdrant, then applies the same
// permission and filter logic as SearchInBucket before fetching content from the DB.
func QdrantSearchInBucket(bucket, query string, limit, filterSubforum, filterTopicType, filterFactionID int, visibleSubforums map[int]bool, db *sql.DB) ([]SearchResultItem, error) {
	qdrantIDs, err := QdrantQuery(SiteFor(db), bucket, query, limit)
	if err != nil || len(qdrantIDs) == 0 {
		return nil, nil
	}

	placeholders := strings.Repeat("?,", len(qdrantIDs)-1) + "?"
	args := make([]interface{}, len(qdrantIDs))
	for i, id := range qdrantIDs {
		args[i] = id
	}

	var metaQuery string
	switch bucket {
	case SonicBucketGamePosts, SonicBucketGeneralPosts, SonicBucketLorePosts:
		metaQuery = fmt.Sprintf(`SELECT p.id, t.subforum_id, t.type FROM posts p JOIN topics t ON p.topic_id = t.id WHERE p.id IN (%s)`, placeholders)
	case SonicBucketCharacters:
		metaQuery = fmt.Sprintf(`SELECT cb.id, t.subforum_id, t.type FROM character_base cb JOIN topics t ON cb.topic_id = t.id WHERE cb.id IN (%s)`, placeholders)
		if filterFactionID != 0 {
			metaQuery += ` AND EXISTS (SELECT 1 FROM character_faction cf WHERE cf.character_id = cb.id AND cf.faction_id = ?)`
			args = append(args, filterFactionID)
		}
	case SonicBucketWantedPosts:
		metaQuery = fmt.Sprintf(`SELECT wc.id, t.subforum_id, t.type FROM wanted_character_base wc JOIN topics t ON wc.topic_id = t.id WHERE wc.id IN (%s)`, placeholders)
	case SonicBucketEpisodes:
		metaQuery = fmt.Sprintf(`SELECT eb.id, t.subforum_id, t.type FROM episode_base eb JOIN topics t ON eb.topic_id = t.id WHERE eb.id IN (%s)`, placeholders)
		if filterFactionID != 0 {
			metaQuery += ` AND EXISTS (SELECT 1 FROM episode_character ec JOIN character_faction cf ON ec.character_id = cf.character_id WHERE ec.episode_id = eb.id AND cf.faction_id = ?)`
			args = append(args, filterFactionID)
		}
	default:
		return nil, fmt.Errorf("unknown bucket: %s", bucket)
	}

	metaRows, err := db.Query(metaQuery, args...)
	if err != nil {
		return nil, err
	}
	defer metaRows.Close()

	allowedIDs := make(map[string]bool)
	for metaRows.Next() {
		var rawID int64
		var subforumID, topicType int
		if err := metaRows.Scan(&rawID, &subforumID, &topicType); err != nil {
			continue
		}
		if !visibleSubforums[subforumID] {
			continue
		}
		if filterSubforum != 0 && subforumID != filterSubforum {
			continue
		}
		if filterTopicType != 0 && topicType != filterTopicType {
			continue
		}
		allowedIDs[strconv.FormatInt(rawID, 10)] = true
	}

	if len(allowedIDs) == 0 {
		return nil, nil
	}

	// Preserve Qdrant similarity ranking order.
	filtered := make([]string, 0, len(allowedIDs))
	for _, id := range qdrantIDs {
		if allowedIDs[id] {
			filtered = append(filtered, id)
		}
	}

	filteredPlaceholders := strings.Repeat("?,", len(filtered)-1) + "?"
	filteredArgs := make([]interface{}, len(filtered))
	for i, id := range filtered {
		filteredArgs[i] = id
	}

	switch bucket {
	case SonicBucketGamePosts, SonicBucketGeneralPosts, SonicBucketLorePosts:
		rows, err := db.Query(fmt.Sprintf(
			`SELECT p.id, p.content, p.topic_id, t.name, t.type
			 FROM posts p JOIN topics t ON p.topic_id = t.id
			 WHERE p.id IN (%s)`, filteredPlaceholders), filteredArgs...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		contentMap := make(map[string]SearchResultItem, len(filtered))
		for rows.Next() {
			var id, topicID int64
			var content, topicName string
			var topicType int
			if err := rows.Scan(&id, &content, &topicID, &topicName, &topicType); err != nil {
				continue
			}
			sid := strconv.FormatInt(id, 10)
			contentMap[sid] = SearchResultItem{
				ID:        sid,
				Content:   extractMatchingParagraphs(content, query),
				TopicID:   &topicID,
				TopicName: topicName,
				TopicType: &topicType,
			}
		}

		results := make([]SearchResultItem, 0, len(filtered))
		for _, id := range filtered {
			if item, ok := contentMap[id]; ok {
				results = append(results, item)
			}
		}
		return results, nil

	default:
		entityName := EntityBuckets[bucket]
		rows, err := db.Query(
			fmt.Sprintf(`SELECT b.*, f.*, t.name AS _topic_name, t.type AS _topic_type
			 FROM %s_base b
			 LEFT JOIN %s_flattened f ON b.id = f.entity_id
			 JOIN topics t ON b.topic_id = t.id
			 WHERE b.id IN (%s)`, entityName, entityName, filteredPlaceholders),
			filteredArgs...,
		)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		cols, err := rows.Columns()
		if err != nil {
			return nil, err
		}

		contentMap := make(map[string]SearchResultItem, len(filtered))
		for rows.Next() {
			id, topicID, topicName, topicType, doc, err := scanFlattenedRowWithTopicID(rows, cols)
			if err != nil {
				continue
			}
			sid := strconv.FormatInt(id, 10)
			contentMap[sid] = SearchResultItem{
				ID:        sid,
				Content:   doc,
				TopicID:   &topicID,
				TopicName: topicName,
				TopicType: &topicType,
			}
		}

		results := make([]SearchResultItem, 0, len(filtered))
		for _, id := range filtered {
			if item, ok := contentMap[id]; ok {
				results = append(results, item)
			}
		}
		return results, nil
	}
}
