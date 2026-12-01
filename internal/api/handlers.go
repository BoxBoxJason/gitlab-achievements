package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"
)

// handleUser serves a user's whole record.
func (a *API) handleUser(resp http.ResponseWriter, req *http.Request) {
	detail, err := a.store.Detail(req.Context(), req.PathValue("ref"))
	if err != nil {
		a.fail(resp, req, err)

		return
	}

	a.writeJSON(resp, detail)
}

// handleUserEXP serves a user's EXP total.
func (a *API) handleUserEXP(resp http.ResponseWriter, req *http.Request) {
	summary, err := a.store.Summary(req.Context(), req.PathValue("ref"))
	if err != nil {
		a.fail(resp, req, err)

		return
	}

	a.writeJSON(resp, summary)
}

// handleLeaderboard serves the top users by EXP.
func (a *API) handleLeaderboard(resp http.ResponseWriter, req *http.Request) {
	slice, err := parsePage(req)
	if err != nil {
		writeError(resp, http.StatusBadRequest, err.Error())

		return
	}

	span, err := parseWindow(req, time.Now())
	if err != nil {
		writeError(resp, http.StatusBadRequest, err.Error())

		return
	}

	board, err := a.store.Leaderboard(req.Context(), slice, span)
	if err != nil {
		a.fail(resp, req, err)

		return
	}

	a.writeJSON(resp, board)
}

// handleCriteriaLeaderboard serves the all-time ranking for one criteria's
// counter.
func (a *API) handleCriteriaLeaderboard(resp http.ResponseWriter, req *http.Request) {
	query := req.URL.Query()
	if query.Has("since") || (query.Has("period") && query.Get("period") != PeriodAll) {
		writeError(resp, http.StatusBadRequest, "per-criteria rankings cover all time only: counters keep totals, not history")

		return
	}

	slice, err := parsePage(req)
	if err != nil {
		writeError(resp, http.StatusBadRequest, err.Error())

		return
	}

	board, err := a.store.criteriaLeaderboard(req.Context(), req.PathValue("criteria"), slice)
	if err != nil {
		a.fail(resp, req, err)

		return
	}

	a.writeJSON(resp, board)
}

// leaderboardLimit parses the limit query parameter, rejecting values
// outside 1..maxLeaderboardLimit.
func leaderboardLimit(raw string) (int, error) {
	if raw == "" {
		return defaultLeaderboardLimit, nil
	}

	limit, err := strconv.Atoi(raw)
	if err != nil {
		return 0, errors.New("limit must be a number")
	}

	if limit < 1 || limit > maxLeaderboardLimit {
		return 0, errors.New("limit must be between 1 and " + strconv.Itoa(maxLeaderboardLimit))
	}

	return limit, nil
}
