package marketplace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	mpapi "github.com/Adyen/agent-marketplace/pkg/marketplace/api"
	"github.com/Adyen/agent-marketplace/pkg/marketplace/store"
)

const retryTestURL = "https://marketplace.example/api"
const retryTestBody = `{"value":"ok"}`

type marketplaceRoundTripFunc func(*http.Request) (*http.Response, error)

func (f marketplaceRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

type retryTestRead struct {
	name string
	want string
	get  func(context.Context, *Client, int64) (string, error)
}

var retryTestReads = []retryTestRead{
	{"json", "ok", func(ctx context.Context, c *Client, _ int64) (string, error) {
		var dst struct{ Value string }
		err := c.getJSONMode(ctx, retryTestURL, &dst, true)
		return dst.Value, err
	}},
	{"raw", retryTestBody, func(ctx context.Context, c *Client, limit int64) (string, error) {
		body, headers, err := c.getRawResponseLimit(ctx, retryTestURL, limit)
		if err == nil && headers.Get("X-Test-Response") != "success" {
			return "", fmt.Errorf("missing success response header: %v", headers)
		}
		return string(body), err
	}},
}

func retryTestClient(t *testing.T, transport marketplaceRoundTripFunc, opts ...Option) *Client {
	t.Helper()
	if transport != nil {
		opts = append(opts, WithHTTPClient(&http.Client{Transport: transport}))
	}
	c, err := NewClient(retryTestURL, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func retryTestResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode:    status,
		Header:        http.Header{"X-Test-Response": {"success"}},
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)),
	}
}

type retryTestBodyCloser struct {
	*strings.Reader
	closed bool
}

func (b *retryTestBodyCloser) Close() error {
	b.closed = true
	return nil
}

// spec: marketplace-api/transient-transport-timeout-recovers-on-retry
func TestMarketplaceGETRetryTransport(t *testing.T) {
	t.Run("default dial deadline", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			base := &http.Transport{
				DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
					deadline, ok := ctx.Deadline()
					if !ok || time.Until(deadline) != 5*time.Second {
						t.Errorf("dial deadline = %v (set: %t), want 5s from now", deadline, ok)
					}
					return nil, io.EOF
				},
			}
			original := http.DefaultTransport
			http.DefaultTransport = base
			t.Cleanup(func() { http.DefaultTransport = original })

			c := retryTestClient(t, nil)
			tr, ok := c.httpClient.Transport.(*http.Transport)
			if !ok || tr == base || tr.TLSHandshakeTimeout != 5*time.Second {
				t.Fatalf("default transport = %T, want an independent transport with a 5s TLS timeout", c.httpClient.Transport)
			}
			if _, err := tr.DialContext(t.Context(), "tcp", "marketplace.example"); err != io.EOF {
				t.Errorf("dial error = %v, want EOF from the base transport dialer", err)
			}
		})
	})
	t.Run("jitter", func(t *testing.T) {
		const base = 250 * time.Millisecond
		low := retryDelay("", 1)
		high := low
		for range 15 {
			delay := retryDelay("", 1)
			low, high = min(low, delay), max(high, delay)
		}
		if low < base*3/4 || high > base*5/4 || low == high {
			t.Errorf("retry delays ranged from %v to %v; want varying delays within %v ±25%%", low, high, base)
		}
	})
	for _, read := range retryTestReads {
		t.Run(read.name, func(t *testing.T) {
			for _, tc := range []struct {
				name    string
				timeout time.Duration
				custom  bool
				exhaust bool
			}{
				{name: "default", timeout: 10 * time.Second},
				{name: "WithTimeout", timeout: time.Second},
				{name: "WithHTTPClient", timeout: 2 * time.Second, custom: true},
				{name: "exhausted", timeout: 10 * time.Second, exhaust: true},
			} {
				t.Run(tc.name, func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						var attempts []time.Time
						var firstFailure time.Time
						transport := marketplaceRoundTripFunc(func(req *http.Request) (*http.Response, error) {
							attempts = append(attempts, time.Now())
							switch len(attempts) {
							case 1:
								<-req.Context().Done()
								firstFailure = time.Now()
								return nil, req.Context().Err()
							case 2:
								if tc.name == "WithTimeout" {
									resp := retryTestResponse(http.StatusOK, retryTestBody)
									resp.Body = io.NopCloser(iotest.ErrReader(io.ErrUnexpectedEOF))
									return resp, nil
								}
								return nil, syscall.ECONNRESET
							default:
								if tc.exhaust {
									return nil, io.ErrUnexpectedEOF
								}
								return retryTestResponse(http.StatusOK, retryTestBody), nil
							}
						})
						var c *Client
						if tc.custom {
							hc := &http.Client{Transport: transport, Timeout: tc.timeout}
							c = retryTestClient(t, nil, WithHTTPClient(hc), WithTimeout(time.Second))
						} else {
							var opts []Option
							if tc.name == "WithTimeout" {
								opts = append(opts, WithTimeout(tc.timeout))
							}
							c = retryTestClient(t, nil, opts...)
							tr, ok := c.httpClient.Transport.(*http.Transport)
							if !ok || tr == http.DefaultTransport || tr.TLSHandshakeTimeout != 5*time.Second {
								t.Errorf("default transport = %T, want an independent transport with a 5s TLS timeout", c.httpClient.Transport)
							}
							c.httpClient.Transport = transport
						}
						got, err := read.get(t.Context(), c, 128)
						if tc.exhaust {
							if !errors.Is(err, io.ErrUnexpectedEOF) || err == io.ErrUnexpectedEOF {
								t.Errorf("error = %v, want wrapped unexpected EOF from the last attempt", err)
							}
						} else if err != nil || got != read.want {
							t.Errorf("result = %q, %v; want recovered response %q", got, err, read.want)
						}
						if len(attempts) != 3 {
							t.Fatalf("attempts = %d, want 3", len(attempts))
						}
						if elapsed := firstFailure.Sub(attempts[0]); elapsed != tc.timeout {
							t.Errorf("per-attempt timeout = %v, want %v", elapsed, tc.timeout)
						}
						for i, delay := range []time.Duration{attempts[1].Sub(firstFailure), attempts[2].Sub(attempts[1])} {
							base := (250 * time.Millisecond) << i
							if delay < base*3/4 || delay > base*5/4 {
								t.Errorf("retry %d delay = %v, want %v ±25%%", i+1, delay, base)
							}
						}
					})
				})
			}
		})
	}
}

// spec: marketplace-api/transient-gateway-and-rate-limit-statuses-retry-and-cap-retry-after
func TestMarketplaceGETRetryStatus(t *testing.T) {
	for _, read := range retryTestReads {
		t.Run(read.name, func(t *testing.T) {
			for _, status := range []int{429, 502, 503, 504} {
				t.Run(http.StatusText(status), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						var bodies []*retryTestBodyCloser
						var attempts []time.Time
						start := time.Now()
						c := retryTestClient(t, func(_ *http.Request) (*http.Response, error) {
							attempts = append(attempts, time.Now())
							attempt := len(bodies) + 1
							if attempt > 3 {
								t.Fatal("started a fourth attempt")
							}
							if attempt > 1 {
								if prev := bodies[attempt-2]; !prev.closed || prev.Len() != 0 {
									t.Errorf("body %d not drained and closed before retry", attempt-1)
								}
							}
							text := fmt.Sprintf(`{"error":"failure %d"}`, attempt)
							resp := retryTestResponse(status, text)
							body := &retryTestBodyCloser{Reader: strings.NewReader(text)}
							bodies = append(bodies, body)
							resp.Body = body
							switch attempt {
							case 1:
								resp.Header.Set("Retry-After", "90")
							case 2:
								resp.Header.Set("Retry-After", time.Now().Add(time.Second).UTC().Format(http.TimeFormat))
							}
							return resp, nil
						})
						_, err := read.get(t.Context(), c, 128)
						var apiErr *APIError
						if !errors.As(err, &apiErr) || apiErr.StatusCode != status || !strings.Contains(apiErr.Detail, "failure 3") {
							t.Errorf("error = %v, want final HTTP %d APIError with failure 3", err, status)
						}
						if len(attempts) != 3 || attempts[1].Sub(start) != 2*time.Second || attempts[2].Sub(start) != 3*time.Second {
							t.Errorf("attempt times = %v from %v; want retries after capped 2s and 1s waits", attempts, start)
						}
					})
				})
			}
		})
	}
	t.Run("unreadable final response", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			attempts := 0
			c := retryTestClient(t, func(_ *http.Request) (*http.Response, error) {
				attempts++
				resp := retryTestResponse(http.StatusServiceUnavailable, "unavailable")
				if attempts == 3 {
					resp.Body = io.NopCloser(iotest.ErrReader(io.ErrUnexpectedEOF))
				}
				return resp, nil
			})
			_, err := c.GetArtifact(t.Context(), "sha256:"+strings.Repeat("a", 64))
			var apiErr *APIError
			if attempts != 3 || !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusServiceUnavailable || !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Fatalf("attempts = %d, error = %v; want 3 attempts, HTTP 503 and unexpected EOF", attempts, err)
			}
		})
	})
	t.Run("oversized gateway error body", func(t *testing.T) {
		text := strings.Repeat("x", 8<<10)
		synctest.Test(t, func(t *testing.T) {
			body := &retryTestBodyCloser{Reader: strings.NewReader(text)}
			attempts := 0
			c := retryTestClient(t, func(_ *http.Request) (*http.Response, error) {
				attempts++
				if attempts == 1 {
					resp := retryTestResponse(http.StatusBadGateway, text)
					resp.Body = body
					return resp, nil
				}
				if !body.closed || body.Len() != 4<<10 {
					t.Errorf("before retry: body has %d bytes remaining, closed = %t; want 4096 bytes remaining and closed", body.Len(), body.closed)
				}
				return retryTestResponse(http.StatusOK, retryTestBody), nil
			})
			got, _, err := c.getRawResponseLimit(t.Context(), retryTestURL, 128)
			if err != nil || string(got) != retryTestBody || attempts != 2 {
				t.Fatalf("body = %q, error = %v, attempts = %d; want %q, no error, and 2 attempts", got, err, attempts, retryTestBody)
			}
		})
		t.Run("exhaustion", func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				attempts := 0
				c := retryTestClient(t, func(_ *http.Request) (*http.Response, error) {
					attempts++
					return retryTestResponse(http.StatusBadGateway, text), nil
				})
				_, err := c.GetArtifact(t.Context(), "sha256:"+strings.Repeat("a", 64))
				var apiErr *APIError
				if attempts != 3 || !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusBadGateway {
					t.Fatalf("attempts = %d, error = %T (%v); want 3 attempts and a 502 APIError", attempts, err, err)
				}
			})
		})
	})
}

// spec: marketplace-api/caller-context-cancellation-or-deadline-stops-retries-immediately
func TestMarketplaceGETRetryContext(t *testing.T) {
	for _, read := range retryTestReads {
		t.Run(read.name, func(t *testing.T) {
			for _, tc := range []struct {
				name string
				wait time.Duration
				want error
			}{
				{"cancel during attempt", 0, context.Canceled},
				{"deadline during backoff", 50 * time.Millisecond, context.DeadlineExceeded},
			} {
				t.Run(tc.name, func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						ctx, cancel := context.WithCancel(t.Context())
						defer cancel()
						if tc.wait > 0 {
							var stop context.CancelFunc
							ctx, stop = context.WithTimeout(ctx, tc.wait)
							defer stop()
						}
						attempts := 0
						c := retryTestClient(t, func(_ *http.Request) (*http.Response, error) {
							attempts++
							if tc.wait == 0 {
								cancel()
								return nil, io.ErrUnexpectedEOF
							}
							return retryTestResponse(http.StatusServiceUnavailable, "unavailable"), nil
						})
						start := time.Now()
						_, err := read.get(ctx, c, 128)
						if !errors.Is(err, tc.want) || err == tc.want || attempts != 1 || time.Since(start) != tc.wait {
							t.Errorf("error = %v, attempts = %d, elapsed = %v; want wrapped %v, 1 attempt, %v", err, attempts, time.Since(start), tc.want, tc.wait)
						}
					})
				})
			}
		})
	}
}

// spec: marketplace-api/non-retryable-http-status-and-policy-errors-do-not-retry
func TestMarketplaceGETRetryTerminal(t *testing.T) {
	for _, read := range retryTestReads {
		t.Run(read.name, func(t *testing.T) {
			check := func(t *testing.T, response *http.Response, limit int64, wantErr func(error) bool) {
				t.Helper()
				synctest.Test(t, func(t *testing.T) {
					attempts := 0
					c := retryTestClient(t, func(_ *http.Request) (*http.Response, error) {
						attempts++
						if attempts == 1 {
							return response, nil
						}
						return retryTestResponse(http.StatusOK, retryTestBody), nil
					})
					start := time.Now()
					_, err := read.get(t.Context(), c, limit)
					if !wantErr(err) || attempts != 1 || time.Since(start) != 0 {
						t.Errorf("error = %v, attempts = %d, elapsed = %v; want terminal error on first attempt", err, attempts, time.Since(start))
					}
				})
			}
			for _, status := range []int{400, 401, 403, 404, 410, 422, 500} {
				t.Run(http.StatusText(status), func(t *testing.T) {
					check(t, retryTestResponse(status, "{}"), 128, func(err error) bool {
						var apiErr *APIError
						return errors.As(err, &apiErr) && apiErr.StatusCode == status
					})
				})
			}
			t.Run("redirect", func(t *testing.T) {
				resp := retryTestResponse(http.StatusFound, "")
				resp.Header.Set("Location", "https://different.example/api")
				check(t, resp, 128, func(err error) bool {
					return err != nil && strings.Contains(err.Error(), "redirect origin is not allowed")
				})
			})
			t.Run("body limit", func(t *testing.T) {
				resp := retryTestResponse(http.StatusOK, retryTestBody)
				limit := int64(1)
				if read.name == "json" {
					resp.ContentLength = 64*1024*1024 + 1
					limit = 128
				}
				check(t, resp, limit, func(err error) bool {
					return err != nil && strings.Contains(err.Error(), "response body exceeds")
				})
			})
			if read.name == "json" {
				t.Run("decode", func(t *testing.T) {
					check(t, retryTestResponse(http.StatusOK, `{"value":3}`), 128, func(err error) bool {
						var typeErr *json.UnmarshalTypeError
						return errors.As(err, &typeErr)
					})
				})
			}
		})
	}
}

func assessedRevision(revision store.ResourceRevision, inspectionDigest ...string) store.AssessedResourceRevision {
	inspection := "sha256:" + strings.Repeat("d", 64)
	if len(inspectionDigest) > 0 {
		inspection = inspectionDigest[0]
	}
	assessment, err := store.FinalizeResourceAssessment(store.ResourceAssessment{
		Coordinate: revision.Coordinate, ContentDigest: revision.ContentDigest,
		AnalyzerVersion: "test-analyzer", PolicyDigest: store.PolicyDigest("sha256:" + strings.Repeat("c", 64)),
		Decision: store.AssessmentDecisionAllow, InspectionManifestDigest: store.RevisionDigest(inspection),
		AssessedAt: time.Unix(1, 0).UTC(),
	})
	if err != nil {
		panic(err)
	}
	return store.AssessedResourceRevision{
		ResourceRevision: revision,
		Assessment:       assessment,
		Occurrence: store.ResourceOccurrence{
			Coordinate: revision.Coordinate, ContentDigest: revision.ContentDigest,
			Commit: strings.Repeat("a", 40), ManifestDigest: store.RevisionDigest("sha256:" + strings.Repeat("b", 64)),
		},
	}
}

func assessedRevisionOccurrence(revision store.ResourceRevision, commit, manifestDigest string) store.AssessedResourceRevision {
	assessed := assessedRevision(revision)
	assessed.Occurrence.Commit = commit
	assessed.Occurrence.ManifestDigest = store.RevisionDigest(manifestDigest)
	return assessed
}

func writeTestWellKnown(w http.ResponseWriter, instanceID string) {
	_ = json.NewEncoder(w).Encode(mpapi.DefaultWellKnown(instanceID, "https://example.com", "https://example.com"))
}

func writeTestRegistry(w http.ResponseWriter, src store.Registry) {
	_ = json.NewEncoder(w).Encode(mpapi.RegistryDTO{
		ID: src.ID, Slug: src.Slug, Aliases: src.Aliases, Origins: src.Origins,
		Ref: src.Ref, Roots: src.Roots, Acquisition: src.Acquisition,
		License: src.License, Listed: src.Listed,
	})
}
