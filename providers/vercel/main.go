// Command pade-provider-vercel is a deployment-owned PADE exec provider.
//
// Deployed bindings use subject-secret-wif: exchange broker-forwarded Cursor
// or GCE identity for federated Google credentials and read a subject-bound
// secret. Cursor tokens use poolId/providerId; Google/GCE tokens use
// gcePoolId/gceProviderId. Omitting fulfillment falls back to
// static-token-file (shared mounted token) for compatibility only — not the
// recommended deployment default.
// Not part of PADE core; not a Vercel SDK or CLI.
//
// Contract: PADE v0.2.1 docs/provider-contract.md (broker-side exec + identity).
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	fulfillmentStaticTokenFile = "static-token-file"
	fulfillmentSubjectSecretWIF = "subject-secret-wif"
)

type identity struct {
	Issuer      string `json:"issuer,omitempty"`
	IssuerAlias string `json:"issuerAlias,omitempty"`
	Subject     string `json:"subject,omitempty"`
	IDToken     string `json:"idToken,omitempty"`
}

type request struct {
	Capability string                 `json:"capability"`
	Operation  string                 `json:"operation"`
	Config     map[string]interface{} `json:"config"`
	Identity   *identity              `json:"identity,omitempty"`
}

type providerConfig struct {
	Fulfillment    string
	TokenFile      string
	TokenEnv       string
	ProjectNumber  string
	PoolID         string
	ProviderID     string
	GCEPoolID      string
	GCEProviderID  string
	SecretIDPrefix string
}

func main() {
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		fail("read stdin: %v", err)
	}
	var req request
	if err := json.Unmarshal(data, &req); err != nil {
		fail("invalid request JSON")
	}

	cfg := configFromMap(req.Config)

	switch req.Operation {
	case "probe":
		status, message, mode := probe(cfg, req.Identity)
		write(map[string]interface{}{
			"status":  status,
			"message": message,
			"meta": map[string]string{
				"capability": req.Capability,
				"mode":       mode,
			},
		})
	case "resolve":
		envName := cfg.TokenEnv
		if envName == "" {
			envName = "VERCEL_TOKEN"
		}
		token, err := resolveToken(cfg, req.Identity)
		if err != nil {
			fail("%v", err)
		}
		write(map[string]interface{}{
			"env": map[string]string{
				envName: token,
			},
		})
	default:
		fail("unsupported operation %q", req.Operation)
	}
}

func configFromMap(m map[string]interface{}) providerConfig {
	if m == nil {
		return providerConfig{Fulfillment: fulfillmentStaticTokenFile}
	}
	fulfillment := stringFrom(m["fulfillment"])
	if fulfillment == "" {
		fulfillment = fulfillmentStaticTokenFile
	}
	prefix := stringFrom(m["secretIdPrefix"])
	if prefix == "" {
		prefix = "vercel-token-sub"
	}
	return providerConfig{
		Fulfillment:    fulfillment,
		TokenFile:      stringFrom(m["tokenFile"]),
		TokenEnv:       stringFrom(m["tokenEnv"]),
		ProjectNumber:  stringFrom(m["projectNumber"]),
		PoolID:         stringFrom(m["poolId"]),
		ProviderID:     stringFrom(m["providerId"]),
		GCEPoolID:      stringFrom(m["gcePoolId"]),
		GCEProviderID:  stringFrom(m["gceProviderId"]),
		SecretIDPrefix: prefix,
	}
}

func stringFrom(v interface{}) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

func probe(cfg providerConfig, id *identity) (status, message, mode string) {
	switch cfg.Fulfillment {
	case fulfillmentSubjectSecretWIF:
		mode = fulfillmentSubjectSecretWIF
		if err := validateWIFConfig(cfg); err != nil {
			return "unavailable", err.Error(), mode
		}
		if id == nil || strings.TrimSpace(id.IDToken) == "" {
			return "unavailable", "broker-verified identity.idToken not provided (PADE identity context required for subject-secret-wif)", mode
		}
		return "available", "subject-secret-wif configured; identity.idToken present", mode
	case fulfillmentStaticTokenFile, "":
		mode = fulfillmentStaticTokenFile
		if cfg.TokenFile == "" {
			return "unavailable", "tokenFile not configured", mode
		}
		token, err := readToken(cfg.TokenFile)
		if err != nil {
			// Safe diagnostics only — never include file contents.
			return "unavailable", err.Error(), mode
		}
		if token == "" {
			return "unavailable", "token file is empty", mode
		}
		return "available", "vercel token file present", mode
	default:
		return "unavailable", fmt.Sprintf("unsupported fulfillment %q", cfg.Fulfillment), cfg.Fulfillment
	}
}

func resolveToken(cfg providerConfig, id *identity) (string, error) {
	switch cfg.Fulfillment {
	case fulfillmentSubjectSecretWIF:
		return resolveSubjectSecretWIF(cfg, id)
	case fulfillmentStaticTokenFile, "":
		return readToken(cfg.TokenFile)
	default:
		return "", fmt.Errorf("unsupported fulfillment %q", cfg.Fulfillment)
	}
}

func readToken(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("tokenFile not configured")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("token file not found")
		}
		return "", fmt.Errorf("token file unreadable")
	}
	return strings.TrimSpace(string(raw)), nil
}

func write(v interface{}) {
	if err := json.NewEncoder(os.Stdout).Encode(v); err != nil {
		fail("encode response: %v", err)
	}
}

func fail(format string, args ...interface{}) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
