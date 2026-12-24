package account

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
)

const (
	sessionCookie = "dwellings_session"
	maxBodyBytes  = 16 << 10
)

// HTTP serves the login endpoints of one portal under its prefix:
//
//	POST <prefix>/api/signup   {email, name, password}   (only with signup on)
//	POST <prefix>/api/login    {email, password}
//	POST <prefix>/api/logout
//	GET  <prefix>/api/me
//
// Bodies and answers are JSON. A login sets the session cookie; the portal's
// own handlers read it back with Current.
type HTTP struct {
	service *Service
	kind    Kind
	prefix  string
	signup  bool
	log     *slog.Logger
}

// NewHTTP creates the login endpoints for accounts of kind under prefix
// ("/agents"). allowSignup mounts the signup route.
func NewHTTP(service *Service, kind Kind, prefix string, allowSignup bool, log *slog.Logger) *HTTP {
	return &HTTP{service: service, kind: kind, prefix: prefix, signup: allowSignup, log: log}
}

// Register mounts the routes on mux.
func (h *HTTP) Register(mux *http.ServeMux) {
	if h.signup {
		mux.HandleFunc("POST "+h.prefix+"/api/signup", h.handleSignUp)
	}
	mux.HandleFunc("POST "+h.prefix+"/api/login", h.handleLogIn)
	mux.HandleFunc("POST "+h.prefix+"/api/logout", h.handleLogOut)
	mux.HandleFunc("GET "+h.prefix+"/api/me", h.handleMe)
}

// Current returns the account logged in on this request, or ErrNotFound.
func (h *HTTP) Current(r *http.Request) (*Account, error) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil, ErrNotFound
	}
	return h.service.BySession(r.Context(), h.kind, cookie.Value)
}

// Require answers 401 and returns nil when nobody is logged in.
func (h *HTTP) Require(w http.ResponseWriter, r *http.Request) *Account {
	current, err := h.Current(r)
	if errors.Is(err, ErrNotFound) {
		WriteError(w, http.StatusUnauthorized, "log in first")
		return nil
	}
	if err != nil {
		h.log.Error("session lookup failed", "error", err)
		WriteError(w, http.StatusInternalServerError, "internal error")
		return nil
	}
	return current
}

type credentials struct {
	Email    string `json:"email"`
	Name     string `json:"name"`
	Password string `json:"password"`
}

// profile is what a portal learns about its own account.
type profile struct {
	Email     string `json:"email"`
	Name      string `json:"name"`
	PublicKey string `json:"public_key"`
}

func (h *HTTP) handleSignUp(w http.ResponseWriter, r *http.Request) {
	var body credentials
	if !decode(w, r, &body) {
		return
	}
	_, err := h.service.SignUp(r.Context(), h.kind, body.Email, body.Name, body.Password)
	switch {
	case errors.Is(err, ErrInvalid):
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	case errors.Is(err, ErrEmailTaken):
		WriteError(w, http.StatusConflict, ErrEmailTaken.Error())
		return
	case err != nil:
		h.log.Error("signup failed", "error", err)
		WriteError(w, http.StatusInternalServerError, "internal error")
		return
	}
	h.logIn(w, r, body)
}

func (h *HTTP) handleLogIn(w http.ResponseWriter, r *http.Request) {
	var body credentials
	if !decode(w, r, &body) {
		return
	}
	h.logIn(w, r, body)
}

func (h *HTTP) logIn(w http.ResponseWriter, r *http.Request, body credentials) {
	found, token, err := h.service.LogIn(r.Context(), h.kind, body.Email, body.Password)
	if errors.Is(err, ErrBadCredentials) {
		WriteError(w, http.StatusUnauthorized, ErrBadCredentials.Error())
		return
	}
	if err != nil {
		h.log.Error("login failed", "error", err)
		WriteError(w, http.StatusInternalServerError, "internal error")
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   int(SessionLifetime.Seconds()),
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
	WriteJSON(w, http.StatusOK, toProfile(found))
}

func (h *HTTP) handleLogOut(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		if err := h.service.LogOut(r.Context(), cookie.Value); err != nil {
			h.log.Error("logout failed", "error", err)
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Path: "/", MaxAge: -1,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
	w.WriteHeader(http.StatusNoContent)
}

func (h *HTTP) handleMe(w http.ResponseWriter, r *http.Request) {
	current := h.Require(w, r)
	if current == nil {
		return
	}
	WriteJSON(w, http.StatusOK, toProfile(current))
}

func toProfile(found *Account) profile {
	return profile{Email: found.Email, Name: found.Name, PublicKey: found.PublicKey}
}

func decode(w http.ResponseWriter, r *http.Request, into any) bool {
	body := http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := json.NewDecoder(body).Decode(into); err != nil {
		WriteError(w, http.StatusBadRequest, "the request body must be a JSON object")
		return false
	}
	return true
}

// WriteJSON writes a JSON answer that no cache may keep.
func WriteJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// WriteError writes {"error": message}.
func WriteError(w http.ResponseWriter, status int, message string) {
	WriteJSON(w, status, map[string]string{"error": message})
}
