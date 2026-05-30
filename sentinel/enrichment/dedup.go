// Semantic entity resolution / dedup (AI/ML API embeddings).
//
// The scale pitch claims "1M contacts dedupe to ~100k companies." This file
// makes the dedup real instead of asserted: we embed each golden account's
// identity (name + domain + about) through the SAME resolved inference client
// the agents use — so it rides the AI/ML API gateway when configured — cluster
// near-duplicates by cosine similarity, and surface candidate clusters.
//
// Merging is GOVERNED, not automatic: dedup produces a steward decision and an
// auditable 'merged' event, consistent with every other write in Sentinel
// (proposal → steward → audit). We never silently collapse two records.
//
// No pgvector: the golden-account set is small, so vectors are cached as JSON
// arrays (account_embeddings) and cosine-compared in Go. Embeddings recompute
// only when an account's identity text actually changes.
package enrichment

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"encore.dev/rlog"
	"encore.dev/storage/sqldb"

	"github.com/google/uuid"
	"github.com/openai/openai-go"
)

// defaultDuplicateThreshold is the cosine-similarity floor above which two
// accounts are treated as the same real-world company. text-embedding-3-small
// puts genuine duplicates (e.g. "Notion Labs" vs "notion.so") well above this
// while keeping distinct companies comfortably below.
const defaultDuplicateThreshold = 0.86

// -----------------------------------------------------------------------------
// Embedder — thin wrapper over the resolved inference client's embeddings API
// -----------------------------------------------------------------------------

// Embedder produces identity vectors. It shares the openai.Client resolved by
// aiprovider, so it speaks to whichever provider (AI/ML API gateway or OpenAI
// direct) the rest of the service uses.
type Embedder struct {
	client openai.Client
	model  string
}

// NewEmbedder constructs an Embedder. An empty model falls back to the
// provider-agnostic default so the service always boots.
func NewEmbedder(client openai.Client, model string) *Embedder {
	if model == "" {
		model = openai.EmbeddingModelTextEmbedding3Small
	}
	return &Embedder{client: client, model: model}
}

// Embed returns one vector per input text, in input order. One round-trip for
// the whole batch.
func (e *Embedder) Embed(ctx context.Context, texts []string) ([][]float64, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	resp, err := e.client.Embeddings.New(ctx, openai.EmbeddingNewParams{
		Model: e.model,
		Input: openai.EmbeddingNewParamsInputUnion{OfArrayOfStrings: texts},
	})
	if err != nil {
		return nil, fmt.Errorf("embeddings (%s): %w", e.model, err)
	}
	out := make([][]float64, len(texts))
	for _, d := range resp.Data {
		idx := int(d.Index)
		if idx < 0 || idx >= len(out) {
			continue
		}
		out[idx] = d.Embedding
	}
	for i := range out {
		if out[i] == nil {
			return nil, fmt.Errorf("embeddings (%s): missing vector for input %d", e.model, i)
		}
	}
	return out, nil
}

// -----------------------------------------------------------------------------
// API: GET /duplicates  — candidate duplicate clusters among golden accounts
// -----------------------------------------------------------------------------

// FindDuplicatesParams carries the optional similarity threshold override.
type FindDuplicatesParams struct {
	Threshold float64 `query:"threshold"`
}

// DuplicateMember is one account inside a candidate cluster.
type DuplicateMember struct {
	AccountID   string `json:"account_id"`
	Name        string `json:"name"`
	Domain      string `json:"domain"`
	FieldCount  int    `json:"field_count"`
	IsCanonical bool   `json:"is_canonical"`
	// Similarity is this member's max cosine similarity to the cluster
	// canonical (1.0 for the canonical itself).
	Similarity float64 `json:"similarity"`
}

// DuplicateCluster is a set of accounts that look like the same company.
type DuplicateCluster struct {
	Members       []DuplicateMember `json:"members"`
	TopSimilarity float64           `json:"top_similarity"`
	// SuggestedCanonicalID is the member we recommend keeping (richest record,
	// tie-broken by oldest) — the steward can override on merge.
	SuggestedCanonicalID string `json:"suggested_canonical_id"`
}

// DuplicatesResponse wraps the clusters plus the parameters used, so the UI can
// show "scanned 28 accounts at threshold 0.86 → 3 candidate merges".
type DuplicatesResponse struct {
	Clusters        []DuplicateCluster `json:"clusters"`
	AccountsScanned int                `json:"accounts_scanned"`
	Threshold       float64            `json:"threshold"`
	Model           string             `json:"model"`
}

// FindDuplicates embeds every golden account (reusing cached vectors), clusters
// near-duplicates, and returns the candidate merges for steward review.
//
//encore:api public method=GET path=/duplicates
func (s *Service) FindDuplicates(ctx context.Context, p *FindDuplicatesParams) (*DuplicatesResponse, error) {
	threshold := defaultDuplicateThreshold
	if p != nil && p.Threshold > 0 && p.Threshold < 1 {
		threshold = p.Threshold
	}

	accounts, err := s.ensureEmbeddings(ctx)
	if err != nil {
		return nil, fmt.Errorf("dedup: ensure embeddings: %w", err)
	}

	clusters := clusterAccounts(accounts, threshold)

	return &DuplicatesResponse{
		Clusters:        clusters,
		AccountsScanned: len(accounts),
		Threshold:       threshold,
		Model:           s.embedder.model,
	}, nil
}

// accountVec is a golden account joined with its identity vector.
type accountVec struct {
	id         uuid.UUID
	name       string
	domain     string
	fieldCount int
	createdAt  int64 // unix seconds, for canonical tie-break
	vector     []float64
}

// ensureEmbeddings loads every golden account, (re)embeds any whose identity
// text changed or that lack a cached vector, upserts the cache, and returns the
// full account+vector set ready for clustering.
func (s *Service) ensureEmbeddings(ctx context.Context) ([]accountVec, error) {
	if s.embedder == nil {
		return nil, fmt.Errorf("embedder not configured")
	}

	rows, err := sentinelDB.Query(ctx, `
		SELECT a.id, a.name, a.domain, a.data::text,
		       COALESCE((SELECT count(*) FROM jsonb_object_keys(a.data)), 0),
		       extract(epoch FROM a.created_at)::bigint,
		       e.identity_text, e.model, e.vector::text
		FROM accounts_golden a
		LEFT JOIN account_embeddings e ON e.account_id = a.id`)
	if err != nil {
		return nil, fmt.Errorf("load accounts: %w", err)
	}
	defer rows.Close()

	type pending struct {
		av       accountVec
		identity string
	}
	var (
		ready   []accountVec
		toEmbed []pending
	)
	for rows.Next() {
		var (
			id                      uuid.UUID
			name, domain, dataStr   string
			fieldCount              int
			createdAt               int64
			cachedText, cachedModel *string
			cachedVec               *string
		)
		if err := rows.Scan(&id, &name, &domain, &dataStr, &fieldCount, &createdAt,
			&cachedText, &cachedModel, &cachedVec); err != nil {
			return nil, fmt.Errorf("scan account: %w", err)
		}
		var data map[string]json.RawMessage
		_ = json.Unmarshal([]byte(dataStr), &data)
		identity := identityText(name, domain, data)

		av := accountVec{id: id, name: name, domain: domain, fieldCount: fieldCount, createdAt: createdAt}

		// Reuse the cached vector only if identity text AND model both match.
		if cachedText != nil && cachedVec != nil && cachedModel != nil &&
			*cachedText == identity && *cachedModel == s.embedder.model {
			var vec []float64
			if json.Unmarshal([]byte(*cachedVec), &vec) == nil && len(vec) > 0 {
				av.vector = vec
				ready = append(ready, av)
				continue
			}
		}
		toEmbed = append(toEmbed, pending{av: av, identity: identity})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate accounts: %w", err)
	}

	// Embed the stragglers in one batch, then upsert each vector.
	if len(toEmbed) > 0 {
		texts := make([]string, len(toEmbed))
		for i, p := range toEmbed {
			texts[i] = p.identity
		}
		vecs, err := s.embedder.Embed(ctx, texts)
		if err != nil {
			return nil, err
		}
		for i, p := range toEmbed {
			p.av.vector = vecs[i]
			ready = append(ready, p.av)
			vecJSON, _ := json.Marshal(vecs[i])
			if _, err := sentinelDB.Exec(ctx, `
				INSERT INTO account_embeddings (account_id, identity_text, model, vector, updated_at)
				VALUES ($1, $2, $3, $4::jsonb, now())
				ON CONFLICT (account_id) DO UPDATE
				SET identity_text = EXCLUDED.identity_text,
				    model = EXCLUDED.model,
				    vector = EXCLUDED.vector,
				    updated_at = now()`,
				p.av.id, p.identity, s.embedder.model, string(vecJSON)); err != nil {
				return nil, fmt.Errorf("upsert embedding for %s: %w", p.av.id, err)
			}
		}
		rlog.Info("dedup: embedded accounts", "count", len(toEmbed), "model", s.embedder.model)
	}

	return ready, nil
}

// identityText builds the string we embed for an account: the signals a human
// uses to decide "is this the same company?" — name, domain, and the about/
// industry blurb when present.
func identityText(name, domain string, data map[string]json.RawMessage) string {
	parts := []string{name, domain}
	for _, k := range []string{"about", "industries", "hq_location"} {
		if raw, ok := data[k]; ok {
			var s string
			if json.Unmarshal(raw, &s) == nil {
				if s = strings.TrimSpace(s); s != "" {
					parts = append(parts, s)
				}
			}
		}
	}
	return strings.Join(parts, " · ")
}

// clusterAccounts links accounts whose vectors exceed the threshold (union-find)
// and shapes each multi-member component into a DuplicateCluster.
func clusterAccounts(accounts []accountVec, threshold float64) []DuplicateCluster {
	n := len(accounts)
	parent := make([]int, n)
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		for parent[x] != x {
			parent[x] = parent[parent[x]]
			x = parent[x]
		}
		return x
	}
	union := func(a, b int) {
		ra, rb := find(a), find(b)
		if ra != rb {
			parent[ra] = rb
		}
	}

	// Pairwise similarity (n is small). Record the best similarity seen per
	// account so we can report it relative to its cluster.
	bestSim := make([]float64, n)
	for i := 0; i < n; i++ {
		for j := i + 1; j < n; j++ {
			sim := cosine(accounts[i].vector, accounts[j].vector)
			if sim >= threshold {
				union(i, j)
				if sim > bestSim[i] {
					bestSim[i] = sim
				}
				if sim > bestSim[j] {
					bestSim[j] = sim
				}
			}
		}
	}

	// Group members by cluster root.
	groups := make(map[int][]int)
	for i := 0; i < n; i++ {
		r := find(i)
		groups[r] = append(groups[r], i)
	}

	var clusters []DuplicateCluster
	for _, idxs := range groups {
		if len(idxs) < 2 {
			continue
		}
		canonical := suggestCanonical(accounts, idxs)
		top := 0.0
		members := make([]DuplicateMember, 0, len(idxs))
		for _, i := range idxs {
			sim := cosine(accounts[i].vector, accounts[canonical].vector)
			if i == canonical {
				sim = 1.0
			}
			if bestSim[i] > top {
				top = bestSim[i]
			}
			members = append(members, DuplicateMember{
				AccountID:   accounts[i].id.String(),
				Name:        accounts[i].name,
				Domain:      accounts[i].domain,
				FieldCount:  accounts[i].fieldCount,
				IsCanonical: i == canonical,
				Similarity:  round2(sim),
			})
		}
		sort.Slice(members, func(a, b int) bool {
			if members[a].IsCanonical != members[b].IsCanonical {
				return members[a].IsCanonical // canonical first
			}
			return members[a].Similarity > members[b].Similarity
		})
		clusters = append(clusters, DuplicateCluster{
			Members:              members,
			TopSimilarity:        round2(top),
			SuggestedCanonicalID: accounts[canonical].id.String(),
		})
	}

	// Strongest candidates first.
	sort.Slice(clusters, func(a, b int) bool {
		return clusters[a].TopSimilarity > clusters[b].TopSimilarity
	})
	return clusters
}

// suggestCanonical returns the index (within accounts) of the member to keep:
// the richest record (most fields), tie-broken by the oldest (smallest
// created_at) so the long-standing row survives.
func suggestCanonical(accounts []accountVec, idxs []int) int {
	best := idxs[0]
	for _, i := range idxs[1:] {
		switch {
		case accounts[i].fieldCount > accounts[best].fieldCount:
			best = i
		case accounts[i].fieldCount == accounts[best].fieldCount &&
			accounts[i].createdAt < accounts[best].createdAt:
			best = i
		}
	}
	return best
}

// cosine returns the cosine similarity of two equal-length vectors. Mismatched
// or zero-norm vectors return 0 (treated as "not similar").
func cosine(a, b []float64) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	var dot, na, nb float64
	for i := range a {
		dot += a[i] * b[i]
		na += a[i] * a[i]
		nb += b[i] * b[i]
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return dot / (math.Sqrt(na) * math.Sqrt(nb))
}

func round2(f float64) float64 {
	return math.Round(f*100) / 100
}

// -----------------------------------------------------------------------------
// API: POST /duplicates/merge  — governed merge of one account into another
// -----------------------------------------------------------------------------

// MergeDuplicatesRequest names the canonical (kept) and duplicate (absorbed)
// accounts plus the steward's rationale for the audit trail.
type MergeDuplicatesRequest struct {
	CanonicalID   string `json:"canonical_id"`
	DuplicateID   string `json:"duplicate_id"`
	StewardReason string `json:"steward_reason,omitempty"`
}

// MergeDuplicatesResponse reports the outcome for the UI.
type MergeDuplicatesResponse struct {
	CanonicalID   string `json:"canonical_id"`
	MergedID      string `json:"merged_id"`
	FieldsAfter   int    `json:"fields_after"`
	ContactsMoved int    `json:"contacts_moved"`
}

// MergeDuplicates merges duplicate into canonical in a single transaction:
// canonical-wins field merge, contact + proposal reassignment, a 'merged' audit
// event, then the duplicate row is deleted. This is the steward-approved write
// — detection (GET /duplicates) only proposes it.
//
//encore:api public method=POST path=/duplicates/merge
func (s *Service) MergeDuplicates(ctx context.Context, req *MergeDuplicatesRequest) (*MergeDuplicatesResponse, error) {
	if req == nil || req.CanonicalID == "" || req.DuplicateID == "" {
		return nil, fmt.Errorf("canonical_id and duplicate_id are required")
	}
	canonical, err := uuid.Parse(req.CanonicalID)
	if err != nil {
		return nil, fmt.Errorf("invalid canonical_id: %w", err)
	}
	duplicate, err := uuid.Parse(req.DuplicateID)
	if err != nil {
		return nil, fmt.Errorf("invalid duplicate_id: %w", err)
	}
	if canonical == duplicate {
		return nil, fmt.Errorf("canonical_id and duplicate_id must differ")
	}
	return mergeAccountsTx(ctx, sentinelDB, canonical, duplicate, stewardID, req.StewardReason)
}

func mergeAccountsTx(
	ctx context.Context,
	db *sqldb.Database,
	canonical, duplicate uuid.UUID,
	stewardID, reason string,
) (result *MergeDuplicatesResponse, err error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("merge: begin tx: %w", err)
	}
	defer func() {
		if err != nil {
			if rbErr := tx.Rollback(); rbErr != nil {
				rlog.Warn("merge: rollback failed", "err", rbErr.Error())
			}
		}
	}()

	// Lock both rows in a stable order (smaller UUID first) to avoid deadlocks.
	first, second := canonical, duplicate
	if duplicate.String() < canonical.String() {
		first, second = duplicate, canonical
	}
	dataByID := map[uuid.UUID]string{}
	for _, id := range []uuid.UUID{first, second} {
		var dataStr string
		if err = tx.QueryRow(ctx, `
			SELECT data::text FROM accounts_golden WHERE id = $1 FOR UPDATE`,
			id,
		).Scan(&dataStr); err != nil {
			return nil, fmt.Errorf("merge: lock account %s: %w", id, err)
		}
		dataByID[id] = dataStr
	}

	// Merge with CANONICAL winning on key conflicts, filling gaps from the
	// duplicate (mergeGoldenData lets `new` win, so new = canonical).
	var canonicalMap map[string]json.RawMessage
	if uErr := json.Unmarshal([]byte(dataByID[canonical]), &canonicalMap); uErr != nil {
		err = fmt.Errorf("merge: parse canonical data: %w", uErr)
		return nil, err
	}
	mergedJSON, mErr := mergeGoldenData([]byte(dataByID[duplicate]), canonicalMap)
	if mErr != nil {
		err = fmt.Errorf("merge: merge data: %w", mErr)
		return nil, err
	}

	if _, err = tx.Exec(ctx, `
		UPDATE accounts_golden SET data = $1::jsonb, updated_at = now() WHERE id = $2`,
		string(mergedJSON), canonical,
	); err != nil {
		return nil, fmt.Errorf("merge: update canonical: %w", err)
	}

	// Reassign the duplicate's contacts + proposals to the canonical account.
	ct, err := tx.Exec(ctx, `
		UPDATE contacts_golden SET account_id = $1, updated_at = now() WHERE account_id = $2`,
		canonical, duplicate,
	)
	if err != nil {
		return nil, fmt.Errorf("merge: reassign contacts: %w", err)
	}
	contactsMoved := int(ct.RowsAffected())

	if _, err = tx.Exec(ctx, `
		UPDATE enrichment_proposals SET account_id = $1 WHERE account_id = $2`,
		canonical, duplicate,
	); err != nil {
		return nil, fmt.Errorf("merge: reassign proposals: %w", err)
	}

	// Append-only 'merged' audit event: before = duplicate's data, after =
	// merged result. This is the governance record dedup must leave behind.
	auditReason := fmt.Sprintf("merged %s into %s", duplicate, canonical)
	if reason != "" {
		auditReason = reason + " | " + auditReason
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO enrichment_audit (
			proposal_id, account_id, action, actor_type, actor_id,
			payload_before, payload_after, reason
		)
		VALUES (NULL, $1, 'merged', 'human', $2, $3::jsonb, $4::jsonb, $5)`,
		canonical, stewardID, dataByID[duplicate], string(mergedJSON), auditReason,
	); err != nil {
		return nil, fmt.Errorf("merge: insert audit: %w", err)
	}

	// Delete the duplicate. Contacts are already reassigned; its embedding and
	// any change_signals cascade-delete (FK ON DELETE CASCADE).
	if _, err = tx.Exec(ctx, `DELETE FROM accounts_golden WHERE id = $1`, duplicate); err != nil {
		return nil, fmt.Errorf("merge: delete duplicate: %w", err)
	}

	if err = tx.Commit(); err != nil {
		return nil, fmt.Errorf("merge: commit: %w", err)
	}

	var merged map[string]json.RawMessage
	_ = json.Unmarshal(mergedJSON, &merged)

	rlog.Info("accounts merged",
		"canonical_id", canonical.String(),
		"merged_id", duplicate.String(),
		"contacts_moved", contactsMoved,
		"fields_after", len(merged),
		"steward", stewardID,
	)

	return &MergeDuplicatesResponse{
		CanonicalID:   canonical.String(),
		MergedID:      duplicate.String(),
		FieldsAfter:   len(merged),
		ContactsMoved: contactsMoved,
	}, nil
}
