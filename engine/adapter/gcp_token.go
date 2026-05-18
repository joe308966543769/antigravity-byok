package adapter

import (
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	gcpTokenURL = "https://oauth2.googleapis.com/token"
	gcpScope    = "https://www.googleapis.com/auth/cloud-platform"
)

// ServiceAccountKey holds the fields we need from a GCP service account JSON file.
type ServiceAccountKey struct {
	Type        string `json:"type"`
	ProjectID   string `json:"project_id"`
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	TokenURI    string `json:"token_uri"`
}

// ParseServiceAccountKey parses a service account JSON file.
func ParseServiceAccountKey(data []byte) (*ServiceAccountKey, error) {
	var sa ServiceAccountKey
	if err := json.Unmarshal(data, &sa); err != nil {
		return nil, fmt.Errorf("parse service account key: %w", err)
	}
	if sa.Type != "service_account" {
		return nil, fmt.Errorf("not a service_account key (got %q)", sa.Type)
	}
	if sa.TokenURI == "" {
		sa.TokenURI = "https://oauth2.googleapis.com/token"
	}
	return &sa, nil
}

// FetchAccessToken exchanges a signed JWT for a GCP access token.
// The returned token is valid for ~1 hour.
func (sa *ServiceAccountKey) FetchAccessToken() (string, error) {
	jwt, err := sa.signedJWT()
	if err != nil {
		return "", fmt.Errorf("sign jwt: %w", err)
	}

	resp, err := http.PostForm(sa.TokenURI, url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"assertion":  {jwt},
	})
	if err != nil {
		return "", fmt.Errorf("token request: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("token endpoint returned %d: %s", resp.StatusCode, string(body))
	}

	var result struct {
		AccessToken string `json:"access_token"`
		Error       string `json:"error"`
		ErrorDesc   string `json:"error_description"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return "", fmt.Errorf("parse token response: %w", err)
	}
	if result.Error != "" {
		return "", fmt.Errorf("token error %s: %s", result.Error, result.ErrorDesc)
	}
	return result.AccessToken, nil
}

// signedJWT builds and signs a JWT assertion for the OAuth2 token exchange.
func (sa *ServiceAccountKey) signedJWT() (string, error) {
	now := time.Now().Unix()

	// Header.
	header := base64URLEncode(mustJSON(map[string]string{
		"alg": "RS256",
		"typ": "JWT",
	}))

	// Claims.
	claims := base64URLEncode(mustJSON(map[string]interface{}{
		"iss":   sa.ClientEmail,
		"sub":   sa.ClientEmail,
		"aud":   gcpTokenURL,
		"scope": gcpScope,
		"iat":   now,
		"exp":   now + 3600,
	}))

	signingInput := header + "." + claims

	// Parse RSA private key.
	key, err := parseRSAPrivateKey(sa.PrivateKey)
	if err != nil {
		return "", err
	}

	sig, err := signRS256(key, []byte(signingInput))
	if err != nil {
		return "", err
	}

	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// signRS256 signs data with RS256 (RSA PKCS1v15 + SHA-256).
func signRS256(key *rsa.PrivateKey, data []byte) ([]byte, error) {
	h := sha256.Sum256(data)

	// Build the DigestInfo prefix for SHA-256 manually (DER encoding).
	// This is what crypto/rsa.SignPKCS1v15 does internally with crypto.SHA256.
	// We replicate it here to avoid importing crypto/rsa with a hash identifier
	// that requires the hash to be registered.
	prefix := []byte{
		0x30, 0x31, // SEQUENCE
		0x30, 0x0d, // SEQUENCE
		0x06, 0x09, // OID
		0x60, 0x86, 0x48, 0x01, 0x65, 0x03, 0x04, 0x02, 0x01, // SHA-256 OID
		0x05, 0x00, // NULL
		0x04, 0x20, // OCTET STRING (32 bytes)
	}
	digestInfo := append(prefix, h[:]...)

	// PKCS#1 v1.5 padding.
	k := key.Size()
	if len(digestInfo)+11 > k {
		return nil, fmt.Errorf("key too small for digest")
	}
	em := make([]byte, k)
	em[0] = 0
	em[1] = 1
	for i := 2; i < k-len(digestInfo)-1; i++ {
		em[i] = 0xff
	}
	em[k-len(digestInfo)-1] = 0
	copy(em[k-len(digestInfo):], digestInfo)

	// RSA private key operation: m^d mod n.
	m := new(big.Int).SetBytes(em)
	c := new(big.Int).Exp(m, key.D, key.N)
	sig := make([]byte, k)
	cBytes := c.Bytes()
	copy(sig[k-len(cBytes):], cBytes)
	return sig, nil
}

// parseRSAPrivateKey parses a PEM-encoded PKCS#8 or PKCS#1 RSA private key.
func parseRSAPrivateKey(pemStr string) (*rsa.PrivateKey, error) {
	// GCP SA keys use \n literals in JSON — replace them.
	pemStr = strings.ReplaceAll(pemStr, `\n`, "\n")

	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		return nil, fmt.Errorf("failed to decode PEM block")
	}

	switch block.Type {
	case "RSA PRIVATE KEY":
		return x509.ParsePKCS1PrivateKey(block.Bytes)
	case "PRIVATE KEY":
		key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, err
		}
		rsaKey, ok := key.(*rsa.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("PKCS8 key is not RSA")
		}
		return rsaKey, nil
	default:
		return nil, fmt.Errorf("unsupported PEM block type: %s", block.Type)
	}
}

func base64URLEncode(data []byte) string {
	return base64.RawURLEncoding.EncodeToString(data)
}

func mustJSON(v interface{}) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

// GCPTokenRefresher manages automatic token refresh for a VertexOpenAIAdapter
// using a service account key file.
type GCPTokenRefresher struct {
	sa  *ServiceAccountKey
	adp *VertexOpenAIAdapter
}

// NewGCPTokenRefresher creates a refresher from raw SA JSON bytes.
func NewGCPTokenRefresher(saJSON []byte, adp *VertexOpenAIAdapter) (*GCPTokenRefresher, error) {
	sa, err := ParseServiceAccountKey(saJSON)
	if err != nil {
		return nil, err
	}
	return &GCPTokenRefresher{sa: sa, adp: adp}, nil
}

// RefreshNow fetches a token immediately and blocks until done.
// Returns an error if the fetch fails.
func (r *GCPTokenRefresher) RefreshNow() error {
	token, err := r.sa.FetchAccessToken()
	if err != nil {
		return err
	}
	r.adp.SetCredentials(token, r.sa.ProjectID)
	log.Printf("[vertex-openai] token refreshed (len=%d)", len(token))
	return nil
}

// StartLoop refreshes the token every 45 minutes. Run in a goroutine.
// Call RefreshNow() first to ensure the token is ready before starting this.
func (r *GCPTokenRefresher) StartLoop() {
	ticker := time.NewTicker(45 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		if err := r.RefreshNow(); err != nil {
			log.Printf("[vertex-openai] token refresh failed: %v", err)
		}
	}
}

// Start fetches a token immediately then refreshes every 45 minutes.
// Blocks forever — run in a goroutine.
func (r *GCPTokenRefresher) Start() {
	if err := r.RefreshNow(); err != nil {
		log.Printf("[vertex-openai] initial token fetch failed: %v", err)
	}
	r.StartLoop()
}

// logGCPTokenError and logGCPTokenRefreshed are kept for compatibility.
func logGCPTokenError(err error)    { _ = err }
func logGCPTokenRefreshed(n int)    { _ = n }
