package lancert

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const cloudflareAPI = "https://api.cloudflare.com/client/v4"

// Cloudflare is the DNS of the zones that an API token can edit. The token
// needs Zone:Read and DNS:Edit on the name's zone, and nothing else.
type Cloudflare struct {
	// Token is the API token.
	Token string
	// API is the address of Cloudflare's API. Empty is the real one.
	API string
	// Client calls the API. Nil is a client with a timeout.
	Client *http.Client
}

// AddTXT implements DNS.
func (c Cloudflare) AddTXT(ctx context.Context, name, value string) (func(context.Context) error, error) {
	zone, err := c.zone(ctx, name)
	if err != nil {
		return nil, err
	}
	var rec struct {
		ID string `json:"id"`
	}
	records := "/zones/" + url.PathEscape(zone) + "/dns_records"
	err = c.call(ctx, http.MethodPost, records, map[string]any{
		"type": "TXT", "name": name, "content": `"` + value + `"`, "ttl": 60,
	}, &rec)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context) error {
		return c.call(ctx, http.MethodDelete, records+"/"+url.PathEscape(rec.ID), nil, nil)
	}, nil
}

// zone returns the ID of the zone that name is in: the longest of its parent
// domains that the token can see.
func (c Cloudflare) zone(ctx context.Context, name string) (string, error) {
	for domain := name; strings.Contains(domain, "."); _, domain, _ = strings.Cut(domain, ".") {
		var zones []struct {
			ID string `json:"id"`
		}
		if err := c.call(ctx, http.MethodGet, "/zones?name="+url.QueryEscape(domain), nil, &zones); err != nil {
			return "", err
		}
		if len(zones) > 0 {
			return zones[0].ID, nil
		}
	}
	return "", fmt.Errorf("the Cloudflare token can't see a zone for %s; it needs Zone:Read and DNS:Edit on it", name)
}

// call sends a request to the API, and decodes its result into out unless
// that's nil.
func (c Cloudflare) call(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	api := c.API
	if api == "" {
		api = cloudflareAPI
	}
	req, err := http.NewRequestWithContext(ctx, method, api+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	client := c.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("call Cloudflare: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	var answer struct {
		Success bool `json:"success"`
		Errors  []struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&answer); err != nil {
		return fmt.Errorf("Cloudflare answered %s with something that isn't JSON", res.Status)
	}
	if !answer.Success {
		var errs []error
		for _, e := range answer.Errors {
			errs = append(errs, fmt.Errorf("%s (%d)", e.Message, e.Code))
		}
		return fmt.Errorf("Cloudflare refused it with %s: %w", res.Status, errors.Join(errs...))
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(answer.Result, out)
}
