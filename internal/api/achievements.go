package api

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"time"

	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-achievements/internal/catalog"
	"github.com/boxboxjason/gitlab-achievements/internal/db"
)

// iconMaxAge is the Cache-Control of achievement icons.
const iconMaxAge = "public, max-age=86400"

// icon is one criteria's image, read out of the binary once.
type icon struct {
	etag string
	data []byte
}

// loadIcons reads every criteria's image from the binary. Images the
// catalog names but the binary lacks are logged and left out.
func loadIcons() map[string]icon {
	icons := map[string]icon{}

	for _, criteria := range catalog.AllCriteria() {
		if criteria.AvatarPath == "" {
			continue
		}

		data, err := readAvatar(criteria.AvatarPath)
		if err != nil {
			zap.L().Warn("the catalog names an achievement icon the binary does not hold",
				zap.String("criteria_key", criteria.Key),
				zap.Error(err),
			)

			continue
		}

		sum := sha256.Sum256(data)
		icons[criteria.Key] = icon{
			data: data,
			etag: `"` + hex.EncodeToString(sum[:16]) + `"`,
		}
	}

	return icons
}

// readAvatar reads one embedded image whole.
func readAvatar(path string) ([]byte, error) {
	file, err := catalog.OpenAvatar(path)
	if err != nil {
		return nil, fmt.Errorf("failed to load an achievement icon: %w", err)
	}

	defer file.Close() //nolint:errcheck // an embedded file has nothing to release

	data, err := io.ReadAll(file)
	if err != nil {
		return nil, fmt.Errorf("failed to read avatar asset %q: %w", path, err)
	}

	return data, nil
}

// AchievementTier is one tier of a criteria in the catalog.
type AchievementTier struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Tier        int64  `json:"tier"`
	Threshold   int64  `json:"threshold"`
	ExpReward   int64  `json:"exp_reward"`
}

// AchievementCriteria is one criteria in the catalog, with every tier it
// stacks.
type AchievementCriteria struct {
	CriteriaKey string            `json:"criteria_key"`
	Category    string            `json:"category"`
	Title       string            `json:"title"`
	IconURL     string            `json:"icon_url,omitempty"`
	Tiers       []AchievementTier `json:"tiers"`
}

// Catalog is every achievement this app awards, grouped by criteria, so a
// frontend can show what there is still to earn and how far away it is.
type Catalog struct {
	Criteria []AchievementCriteria `json:"criteria"`
}

// handleAchievements serves the catalog: tiers from the stored definitions,
// and category, title and icon from the catalog in code.
func (a *API) handleAchievements(resp http.ResponseWriter, req *http.Request) {
	var definitions []db.AchievementDefinition

	err := a.store.conn.WithContext(req.Context()).Order("criteria_key ASC, tier ASC").Find(&definitions).Error
	if err != nil {
		a.fail(resp, req, fmt.Errorf("failed to load achievement definitions: %w", err))

		return
	}

	a.writeJSON(resp, buildCatalog(definitions, a.icons))
}

// buildCatalog groups definitions by criteria, in catalog order, giving an
// icon URL to the criteria icons holds an image for.
func buildCatalog(definitions []db.AchievementDefinition, icons map[string]icon) Catalog {
	byCriteria := map[string][]AchievementTier{}

	for i := range definitions {
		definition := &definitions[i]

		byCriteria[definition.CriteriaKey] = append(byCriteria[definition.CriteriaKey], AchievementTier{
			Name:        definition.Name,
			Description: definition.Description,
			Tier:        definition.Tier,
			Threshold:   definition.Threshold,
			ExpReward:   definition.ExpReward,
		})
	}

	known := catalog.AllCriteria()
	criteria := make([]AchievementCriteria, 0, len(byCriteria))

	for _, entry := range known {
		tiers, ok := byCriteria[entry.Key]
		if !ok {
			continue
		}

		delete(byCriteria, entry.Key)

		criteria = append(criteria, criteriaOf(entry.Key, entry.Category, entry.Title, tiers, iconURL(icons, entry.Key)))
	}

	// Criteria the database holds but the catalog no longer has are listed
	// uncategorized and without an icon.
	leftover := make([]AchievementCriteria, 0, len(byCriteria))
	for key, tiers := range byCriteria {
		leftover = append(leftover, criteriaOf(key, "", key, tiers, ""))
	}

	slices.SortFunc(leftover, func(a, b AchievementCriteria) int {
		return cmp.Compare(a.CriteriaKey, b.CriteriaKey)
	})

	return Catalog{Criteria: append(criteria, leftover...)}
}

// criteriaOf assembles one catalog row.
func criteriaOf(key, category, title string, tiers []AchievementTier, icon string) AchievementCriteria {
	return AchievementCriteria{
		CriteriaKey: key,
		Category:    category,
		Title:       title,
		Tiers:       tiers,
		IconURL:     icon,
	}
}

// iconURL returns the URL of the criteria's icon, or "" when icons has none.
func iconURL(icons map[string]icon, criteriaKey string) string {
	if _, ok := icons[criteriaKey]; !ok {
		return ""
	}

	return PathPrefix + "achievements/" + url.PathEscape(criteriaKey) + "/icon"
}

// handleAchievementIcon serves a criteria's art, without tier marker, from
// the copy compiled into the binary, with an ETag.
func (a *API) handleAchievementIcon(resp http.ResponseWriter, req *http.Request) {
	image, ok := a.icons[req.PathValue("criteria")]
	if !ok {
		writeError(resp, http.StatusNotFound, "no icon for this criteria")

		return
	}

	resp.Header().Set("Content-Type", "image/png")
	resp.Header().Set("Cache-Control", iconMaxAge)
	resp.Header().Set("ETag", image.etag)
	resp.Header().Set("X-Content-Type-Options", "nosniff")

	http.ServeContent(resp, req, "", time.Time{}, bytes.NewReader(image.data))
}
