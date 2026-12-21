package auth

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/equinor/radix-cli/pkg/config"
	"github.com/gofrs/flock"
	"github.com/pkg/browser"
	"golang.org/x/oauth2"
)

const (
	localIssuer      = "https://keycloak.127-0-0-1.nip.io:32000/realms/radix"
	localRedirectURL = "http://127.0.0.1:18000/callback"
)

type Local struct {
	oauth     oauth2.Config
	tokenFile string
}

func NewLocal() *Local {
	return &Local{
		oauth: oauth2.Config{
			ClientID: "radix-cli",
			Endpoint: oauth2.Endpoint{
				AuthURL:   localIssuer + "/protocol/openid-connect/auth",
				TokenURL:  localIssuer + "/protocol/openid-connect/token",
				AuthStyle: oauth2.AuthStyleInParams,
			},
			RedirectURL: localRedirectURL,
			Scopes:      []string{"openid", "profile", "email"},
		},
		tokenFile: filepath.Join(config.RadixConfigDir, "radix-dev-auth.json"),
	}
}

func (a *Local) Login(ctx context.Context) error {
	listener, err := net.Listen("tcp", "127.0.0.1:18000")
	if err != nil {
		return fmt.Errorf("start local login callback: %w", err)
	}
	return a.login(ctx, listener, browser.OpenURL, os.Stdout)
}

func (a *Local) login(ctx context.Context, listener net.Listener, openURL func(string) error, output io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	state := oauth2.GenerateVerifier()
	verifier := oauth2.GenerateVerifier()
	type callback struct {
		code string
		err  error
	}
	result := make(chan callback, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || subtle.ConstantTimeCompare([]byte(r.URL.Query().Get("state")), []byte(state)) != 1 {
			http.Error(w, "Invalid login response", http.StatusBadRequest)
			return
		}
		response := callback{code: r.URL.Query().Get("code")}
		if oauthError := r.URL.Query().Get("error"); oauthError != "" {
			response.err = fmt.Errorf("keycloak login failed: %s", oauthError)
		} else if response.code == "" {
			response.err = errors.New("keycloak login returned no authorization code")
		}
		if response.err != nil {
			http.Error(w, "Login failed. Return to the terminal.", http.StatusBadRequest)
		} else {
			_, _ = io.WriteString(w, "Login received. You can return to the terminal.")
		}
		select {
		case result <- response:
		default:
		}
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	serverErrors := make(chan error, 1)
	go func() { serverErrors <- server.Serve(listener) }()
	defer server.Close()

	loginURL := a.oauth.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier))
	fmt.Fprintf(output, "Open this URL to log in to radix-dev:\n%s\n", loginURL)
	if err := openURL(loginURL); err != nil {
		fmt.Fprintf(output, "Could not open a browser: %v\n", err)
	}

	select {
	case <-ctx.Done():
		return fmt.Errorf("local login: %w", ctx.Err())
	case err := <-serverErrors:
		return fmt.Errorf("local login callback: %w", err)
	case response := <-result:
		if response.err != nil {
			return response.err
		}
		return a.withCredentialLock(ctx, func() error {
			token, err := a.oauth.Exchange(ctx, response.code, oauth2.VerifierOption(verifier))
			if err != nil {
				return fmt.Errorf("exchange Keycloak authorization code: %w", err)
			}
			if token.AccessToken == "" || token.RefreshToken == "" || token.Expiry.IsZero() {
				return errors.New("keycloak did not return an access token, expiry and refresh token")
			}
			return a.saveToken(token)
		})
	}
}

func (a *Local) GetAccessToken(ctx context.Context, _ []string) (AccessToken, error) {
	var token AccessToken
	err := a.withCredentialLock(ctx, func() error {
		var err error
		token, err = a.getAccessToken(ctx)
		return err
	})
	return token, err
}

func (a *Local) getAccessToken(ctx context.Context) (AccessToken, error) {
	data, err := os.ReadFile(a.tokenFile)
	if errors.Is(err, os.ErrNotExist) {
		return AccessToken{}, errors.New("not logged in to radix-dev; run rx login")
	}
	if err != nil {
		return AccessToken{}, fmt.Errorf("read radix-dev credentials: %w", err)
	}
	var token oauth2.Token
	if err := json.Unmarshal(data, &token); err != nil {
		return AccessToken{}, fmt.Errorf("read radix-dev credentials: %w", err)
	}
	if token.AccessToken == "" || token.RefreshToken == "" || token.Expiry.IsZero() {
		return AccessToken{}, errors.New("invalid radix-dev credentials; run rx login")
	}
	refreshed, err := a.oauth.TokenSource(ctx, &token).Token()
	if err != nil {
		return AccessToken{}, fmt.Errorf("refresh radix-dev credentials (run rx login if the session expired): %w", err)
	}
	if refreshed.AccessToken == "" || refreshed.RefreshToken == "" || refreshed.Expiry.IsZero() {
		return AccessToken{}, errors.New("keycloak returned invalid refreshed credentials; run rx login")
	}
	if refreshed.AccessToken != token.AccessToken || refreshed.RefreshToken != token.RefreshToken || !refreshed.Expiry.Equal(token.Expiry) {
		if err := a.saveToken(refreshed); err != nil {
			return AccessToken{}, err
		}
	}
	return AccessToken{Token: refreshed.AccessToken, ExpiresOn: refreshed.Expiry}, nil
}

func (a *Local) withCredentialLock(ctx context.Context, operation func() error) (err error) {
	// Keep the lock file stable across atomic credential-file replacements.
	lock := flock.New(a.tokenFile + ".lock")
	locked, err := lock.TryLockContext(ctx, 50*time.Millisecond)
	if err != nil {
		return fmt.Errorf("lock radix-dev credentials: %w", err)
	}
	if !locked {
		return errors.New("could not lock radix-dev credentials")
	}
	defer func() {
		if unlockErr := lock.Unlock(); unlockErr != nil {
			err = errors.Join(err, fmt.Errorf("unlock radix-dev credentials: %w", unlockErr))
		}
	}()
	return operation()
}

func (a *Local) saveToken(token *oauth2.Token) error {
	data, err := json.Marshal(token)
	if err != nil {
		return fmt.Errorf("encode radix-dev credentials: %w", err)
	}
	file, err := os.CreateTemp(filepath.Dir(a.tokenFile), ".radix-dev-auth-*")
	if err != nil {
		return fmt.Errorf("create radix-dev credentials: %w", err)
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(data); err != nil {
		file.Close()
		return fmt.Errorf("write radix-dev credentials: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("write radix-dev credentials: %w", err)
	}
	if err := os.Rename(file.Name(), a.tokenFile); err != nil {
		return fmt.Errorf("save radix-dev credentials: %w", err)
	}
	return nil
}

func (a *Local) Logout() error {
	return a.withCredentialLock(context.Background(), func() error {
		if err := os.Remove(a.tokenFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("remove radix-dev credentials: %w", err)
		}
		return nil
	})
}
