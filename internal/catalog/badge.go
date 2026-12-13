package catalog

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	pathpkg "path"
	"strings"
	"sync"
)

// Tier badges are a criteria's art with a marker drawn in the bottom-right
// corner: the marker's colour is the tier's band (bronze, silver, gold,
// purple, three tiers each) and its number of pips is the tier within the
// band.

const (
	// artGrid is the pixel grid the art is authored on (see assets/gen.py).
	// The marker is laid out on the same grid.
	artGrid = 32
	// pipSize is one pip's side, in art pixels, its keyline included.
	// Neighbouring pips share a keyline column.
	pipSize = 6
	// pipFace is the side of a pip's face, inside its keyline.
	pipFace = pipSize - 2
	// pipsPerBand is how many tiers a band spans, and so the most pips a
	// marker ever shows.
	pipsPerBand = 3
)

// tierBand is one band's pair of colours: the pip's face, and the shade on
// its bottom row that gives it the same lighting as the art.
type tierBand struct {
	fill  color.NRGBA
	shade color.NRGBA
}

//nolint:gochecknoglobals,mnd // a fixed palette, read-only; the channels are the palette's data, not constants
var (
	// tierBands runs from the lowest band up. Keep it in sync with
	// web/src/components/TierPips.vue.
	tierBands = [...]tierBand{
		{fill: color.NRGBA{R: 205, G: 127, B: 50, A: 255}, shade: color.NRGBA{R: 150, G: 86, B: 30, A: 255}},    // bronze
		{fill: color.NRGBA{R: 200, G: 206, B: 216, A: 255}, shade: color.NRGBA{R: 140, G: 148, B: 162, A: 255}}, // silver
		{fill: color.NRGBA{R: 255, G: 200, B: 40, A: 255}, shade: color.NRGBA{R: 200, G: 140, B: 0, A: 255}},    // gold
		{fill: color.NRGBA{R: 190, G: 80, B: 255, A: 255}, shade: color.NRGBA{R: 120, G: 30, B: 190, A: 255}},   // purple
	}

	// keyline is the art's outline colour (PALETTE['K'] in gen.py).
	keyline = color.NRGBA{R: 27, G: 27, B: 31, A: 255}
)

// MaxBadgedTier is the highest tier with a distinct badge.
const MaxBadgedTier = int64(len(tierBands) * pipsPerBand)

// marker is how a tier is drawn: in which band and with how many pips.
type marker struct {
	band tierBand
	pips int
}

// tierMarker returns the marker for a tier. Tiers number from 1.
//
// Proof: CAT-BADGE-1 in _proofs/Proofs/Catalog/Badge.lean.
func tierMarker(tier int64) marker {
	index := int(max(tier, 1) - 1)
	band := min(index/pipsPerBand, len(tierBands)-1)

	return marker{band: tierBands[band], pips: index - band*pipsPerBand + 1}
}

// Avatar is one tier's badge, ready to upload.
type Avatar struct {
	// Key identifies the image: the asset path plus a digest of PNG.
	Key string
	// FileName is the upload file name. It carries the same digest as Key.
	FileName string
	// PNG is the image itself.
	PNG []byte
}

//nolint:gochecknoglobals // a memo of pure renders of compiled-in assets
var badges sync.Map // badgeID -> Avatar

type badgeID struct {
	path string
	tier int64
}

// renderBadge returns the badge for one tier of the art at path. Rendered
// badges are memoized.
func renderBadge(path string, tier int64) (Avatar, error) {
	memoKey := badgeID{path: path, tier: tier}
	if cached, ok := badges.Load(memoKey); ok {
		if avatar, isAvatar := cached.(Avatar); isAvatar {
			return avatar, nil
		}
	}

	art, err := readAvatar(path)
	if err != nil {
		return Avatar{}, err
	}

	data, err := drawTierMarker(art, tier)
	if err != nil {
		return Avatar{}, fmt.Errorf("avatar asset %q: %w", path, err)
	}

	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:8])
	rendered := Avatar{
		PNG:      data,
		Key:      path + "#" + digest,
		FileName: strings.TrimSuffix(pathpkg.Base(path), ".png") + "-" + digest + ".png",
	}
	badges.Store(memoKey, rendered)

	return rendered, nil
}

// drawTierMarker returns the PNG art with tier's marker drawn into its
// bottom-right corner. The art must be square and a multiple of artGrid.
func drawTierMarker(art []byte, tier int64) ([]byte, error) {
	src, err := png.Decode(bytes.NewReader(art))
	if err != nil {
		return nil, fmt.Errorf("failed to decode: %w", err)
	}

	bounds := src.Bounds()
	if bounds.Dx() != bounds.Dy() || bounds.Dx()%artGrid != 0 {
		return nil, fmt.Errorf("is %dx%d, need a square multiple of %d to draw a tier marker on",
			bounds.Dx(), bounds.Dy(), artGrid)
	}

	img := image.NewNRGBA(image.Rect(0, 0, bounds.Dx(), bounds.Dy()))
	draw.Draw(img, img.Bounds(), src, bounds.Min, draw.Src)

	scale := bounds.Dx() / artGrid
	fill := func(x, y, w, h int, c color.NRGBA) {
		rect := image.Rect(x*scale, y*scale, (x+w)*scale, (y+h)*scale)
		draw.Draw(img, rect, image.NewUniform(c), image.Point{}, draw.Src)
	}

	mark := tierMarker(tier)
	step := pipSize - 1
	left := artGrid - (mark.pips*step + 1)
	top := artGrid - pipSize

	for pip := range mark.pips {
		x := left + pip*step
		fill(x, top, pipSize, pipSize, keyline)
		fill(x+1, top+1, pipFace, pipFace, mark.band.fill)
		fill(x+1, top+pipFace, pipFace, 1, mark.band.shade)
	}

	var out bytes.Buffer

	err = png.Encode(&out, img)
	if err != nil {
		return nil, fmt.Errorf("failed to encode: %w", err)
	}

	return out.Bytes(), nil
}
