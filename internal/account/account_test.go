package account_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dwellingtw/backend/internal/account"
	"github.com/dwellingtw/backend/internal/account/accounttest"
)

const goodPassword = "correct horse"

func TestPassword_HashVerifies(t *testing.T) {
	hash, err := account.HashPassword(goodPassword)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(hash, goodPassword) {
		t.Fatal("the hash contains the password")
	}
	if !account.VerifyPassword(goodPassword, hash) {
		t.Error("the right password does not verify")
	}
	if account.VerifyPassword("wrong horse", hash) {
		t.Error("a wrong password verifies")
	}
	for _, malformed := range []string{"", "plain", "pbkdf2-sha256$x$a$b", "md5$1$a$b"} {
		if account.VerifyPassword(goodPassword, malformed) {
			t.Errorf("malformed hash %q verifies", malformed)
		}
	}
}

func TestSignUp_Validates(t *testing.T) {
	service := account.NewService(accounttest.NewStore())
	ctx := context.Background()
	for name, input := range map[string][3]string{
		"bad email":      {"not-an-email", "Ann", goodPassword},
		"no name":        {"ann@example.com", " ", goodPassword},
		"short password": {"ann@example.com", "Ann", "short"},
	} {
		if _, err := service.SignUp(ctx, account.KindAgent, input[0], input[1], input[2]); !errors.Is(err, account.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	created, err := service.SignUp(ctx, account.KindAgent, "  Ann@Example.com ", "Ann", goodPassword)
	if err != nil {
		t.Fatal(err)
	}
	if created.Email != "ann@example.com" || created.PublicKey == "" || created.PasswordHash == goodPassword {
		t.Errorf("created = %+v", created)
	}
	if _, err := service.SignUp(ctx, account.KindPartner, "ann@example.com", "Other", goodPassword); !errors.Is(err, account.ErrEmailTaken) {
		t.Errorf("duplicate email: err = %v, want ErrEmailTaken", err)
	}
}

func TestLogIn_SessionBelongsToOneKind(t *testing.T) {
	service := account.NewService(accounttest.NewStore())
	ctx := context.Background()
	if _, err := service.SignUp(ctx, account.KindAgent, "ann@example.com", "Ann", goodPassword); err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.LogIn(ctx, account.KindAgent, "ann@example.com", "wrong horse"); !errors.Is(err, account.ErrBadCredentials) {
		t.Errorf("wrong password: err = %v", err)
	}
	if _, _, err := service.LogIn(ctx, account.KindAgent, "nobody@example.com", goodPassword); !errors.Is(err, account.ErrBadCredentials) {
		t.Errorf("unknown email: err = %v", err)
	}
	// An agent cannot log in to the partner portal.
	if _, _, err := service.LogIn(ctx, account.KindPartner, "ann@example.com", goodPassword); !errors.Is(err, account.ErrBadCredentials) {
		t.Errorf("other portal: err = %v", err)
	}

	_, token, err := service.LogIn(ctx, account.KindAgent, "ANN@example.com", goodPassword)
	if err != nil {
		t.Fatal(err)
	}
	if found, err := service.BySession(ctx, account.KindAgent, token); err != nil || found.Email != "ann@example.com" {
		t.Errorf("session = %+v %v", found, err)
	}
	if _, err := service.BySession(ctx, account.KindPartner, token); !errors.Is(err, account.ErrNotFound) {
		t.Errorf("agent session on the partner portal: err = %v", err)
	}
	if err := service.LogOut(ctx, token); err != nil {
		t.Fatal(err)
	}
	if _, err := service.BySession(ctx, account.KindAgent, token); !errors.Is(err, account.ErrNotFound) {
		t.Errorf("after logout: err = %v", err)
	}
}

func newMux(kind account.Kind, prefix string, allowSignup bool) *http.ServeMux {
	service := account.NewService(accounttest.NewStore())
	mux := http.NewServeMux()
	account.NewHTTP(service, kind, prefix, allowSignup, slog.New(slog.NewTextHandler(io.Discard, nil))).Register(mux)
	return mux
}

func post(mux *http.ServeMux, path string, body any, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	encoded, _ := json.Marshal(body)
	request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(encoded))
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)
	return recorder
}

func TestHTTP_SignUpLogsInAndMeReadsTheCookie(t *testing.T) {
	mux := newMux(account.KindAgent, "/agents", true)
	signup := post(mux, "/agents/api/signup", map[string]string{"email": "ann@example.com", "name": "Ann", "password": goodPassword})
	if signup.Code != http.StatusOK {
		t.Fatalf("signup = %d: %s", signup.Code, signup.Body.String())
	}
	cookies := signup.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("session cookie = %+v", cookies)
	}
	if strings.Contains(signup.Body.String(), "password") {
		t.Errorf("the answer mentions the password: %s", signup.Body.String())
	}

	me := httptest.NewRequest(http.MethodGet, "/agents/api/me", nil)
	me.AddCookie(cookies[0])
	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, me)
	if recorder.Code != http.StatusOK || !strings.Contains(recorder.Body.String(), "ann@example.com") {
		t.Errorf("me = %d: %s", recorder.Code, recorder.Body.String())
	}

	anonymous := httptest.NewRecorder()
	mux.ServeHTTP(anonymous, httptest.NewRequest(http.MethodGet, "/agents/api/me", nil))
	if anonymous.Code != http.StatusUnauthorized {
		t.Errorf("me without a cookie = %d, want 401", anonymous.Code)
	}

	if logout := post(mux, "/agents/api/logout", nil, cookies[0]); logout.Code != http.StatusNoContent {
		t.Errorf("logout = %d", logout.Code)
	}
	afterLogout := httptest.NewRequest(http.MethodGet, "/agents/api/me", nil)
	afterLogout.AddCookie(cookies[0])
	recorder = httptest.NewRecorder()
	mux.ServeHTTP(recorder, afterLogout)
	if recorder.Code != http.StatusUnauthorized {
		t.Errorf("me after logout = %d, want 401", recorder.Code)
	}
}

func TestHTTP_StatusCodes(t *testing.T) {
	mux := newMux(account.KindAgent, "/agents", true)
	good := map[string]string{"email": "ann@example.com", "name": "Ann", "password": goodPassword}
	post(mux, "/agents/api/signup", good)
	if again := post(mux, "/agents/api/signup", good); again.Code != http.StatusConflict {
		t.Errorf("second signup = %d, want 409", again.Code)
	}
	if weak := post(mux, "/agents/api/signup", map[string]string{"email": "bob@example.com", "name": "Bob", "password": "short"}); weak.Code != http.StatusBadRequest {
		t.Errorf("short password = %d, want 400", weak.Code)
	}
	if wrong := post(mux, "/agents/api/login", map[string]string{"email": "ann@example.com", "password": "wrong horse"}); wrong.Code != http.StatusUnauthorized {
		t.Errorf("wrong password = %d, want 401", wrong.Code)
	}

	// Partners cannot sign up: the route is not mounted.
	partners := newMux(account.KindPartner, "/partners", false)
	if signup := post(partners, "/partners/api/signup", good); signup.Code != http.StatusNotFound {
		t.Errorf("partner signup = %d, want 404", signup.Code)
	}
}
