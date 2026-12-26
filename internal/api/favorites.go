package api

import (
	"net/http"
	"strings"
)

// favoritesCacheControl keeps a viewer's favorites out of every cache: they
// are per email and change the moment the viewer scans an agent's QR code.
const favoritesCacheControl = "no-store"

// handleFavorites serves a viewer's favorites.
//
//	@Summary		List a viewer's favorites
//	@Description	The listings of the real-estate agents whose QR code this viewer scanned, newest first. The TV app calls it after login with the viewer's email. An email tied to no agent gets an empty list.
//	@Tags			properties
//	@Produce		json
//	@Param			email	query		string	true	"The viewer's email address"
//	@Success		200		{object}	listResponse
//	@Failure		400		{object}	errorResponse
//	@Failure		500		{object}	errorResponse
//	@Router			/api/v1/favorites [get]
func (a *API) handleFavorites(w http.ResponseWriter, r *http.Request) {
	email := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("email")))
	if email == "" {
		writeError(w, http.StatusBadRequest, "email is required")
		return
	}
	ids, err := a.favorites.FavoriteIDs(r.Context(), email)
	if err != nil {
		a.log.Error("favorite ids failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	props, err := a.favoriteListings.ListByIDs(r.Context(), ids)
	if err != nil {
		a.log.Error("favorite listings failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return
	}
	resp := listResponse{adTags: a.ads, Total: len(props), Results: make([]listItem, 0, len(props))}
	for i := range props {
		resp.Results = append(resp.Results, toListItem(&props[i]))
	}
	writeJSONCache(w, http.StatusOK, resp, favoritesCacheControl)
}
