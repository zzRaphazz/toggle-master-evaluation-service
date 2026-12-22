package main

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRunEvaluationLogic(t *testing.T) {
	tests := []struct {
		name string
		info *CombinedFlagInfo
		want bool
	}{
		{
			name: "missing flag is disabled",
			info: &CombinedFlagInfo{},
			want: false,
		},
		{
			name: "disabled flag stays disabled",
			info: &CombinedFlagInfo{Flag: &Flag{Name: "new-ui", IsEnabled: false}},
			want: false,
		},
		{
			name: "enabled flag without a rule is enabled for everyone",
			info: &CombinedFlagInfo{Flag: &Flag{Name: "new-ui", IsEnabled: true}},
			want: true,
		},
		{
			name: "disabled rule is treated as no restriction",
			info: &CombinedFlagInfo{
				Flag: &Flag{Name: "new-ui", IsEnabled: true},
				Rule: &TargetingRule{IsEnabled: false},
			},
			want: true,
		},
		{
			name: "unsupported rule type is disabled",
			info: &CombinedFlagInfo{
				Flag: &Flag{Name: "new-ui", IsEnabled: true},
				Rule: &TargetingRule{
					IsEnabled: true,
					Rules:     Rule{Type: "UNKNOWN", Value: 100.0},
				},
			},
			want: false,
		},
		{
			name: "non-numeric percentage is disabled",
			info: &CombinedFlagInfo{
				Flag: &Flag{Name: "new-ui", IsEnabled: true},
				Rule: &TargetingRule{
					IsEnabled: true,
					Rules:     Rule{Type: "PERCENTAGE", Value: "50"},
				},
			},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := (&App{}).runEvaluationLogic(tt.info, "user-123"); got != tt.want {
				t.Fatalf("runEvaluationLogic() = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestRunEvaluationLogicPercentageBoundary(t *testing.T) {
	const userID = "user-123"
	const flagName = "new-ui"
	bucket := getDeterministicBucket(userID + flagName)

	info := &CombinedFlagInfo{
		Flag: &Flag{Name: flagName, IsEnabled: true},
		Rule: &TargetingRule{
			IsEnabled: true,
			Rules:     Rule{Type: "PERCENTAGE", Value: float64(bucket)},
		},
	}
	if (&App{}).runEvaluationLogic(info, userID) {
		t.Fatalf("user bucket %d should not pass a percentage equal to the bucket", bucket)
	}

	info.Rule.Rules.Value = float64(bucket + 1)
	if !(&App{}).runEvaluationLogic(info, userID) {
		t.Fatalf("user bucket %d should pass a percentage of %d", bucket, bucket+1)
	}
}

func TestGetDeterministicBucket(t *testing.T) {
	const input = "user-123new-ui"

	first := getDeterministicBucket(input)
	if second := getDeterministicBucket(input); first != second {
		t.Fatalf("getDeterministicBucket() = %d and %d for the same input", first, second)
	}
	if first < 0 || first > 99 {
		t.Fatalf("getDeterministicBucket() = %d, want a value in [0, 99]", first)
	}
}

func TestFetchService(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		body       string
		wantErr    bool
	}{
		{name: "success", statusCode: http.StatusOK, body: `{"name":"checkout","is_enabled":true}`},
		{name: "not found", statusCode: http.StatusNotFound, wantErr: true},
		{name: "upstream error", statusCode: http.StatusBadGateway, wantErr: true},
		{name: "invalid JSON", statusCode: http.StatusOK, body: `{`, wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
					t.Errorf("authorization header = %q, want %q", got, "Bearer test-key")
				}
				w.WriteHeader(test.statusCode)
				_, _ = io.WriteString(w, test.body)
			}))
			defer server.Close()

			flag, err := fetchService[Flag](server.Client(), server.URL, "flag-service", "checkout", "test-key")
			if test.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				if test.statusCode == http.StatusNotFound {
					var notFound *NotFoundError
					if !errors.As(err, &notFound) {
						t.Fatalf("error = %T, want *NotFoundError", err)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("fetchService() error = %v", err)
			}
			if flag.Name != "checkout" || !flag.IsEnabled {
				t.Fatalf("fetchService() = %+v, want enabled checkout flag", flag)
			}
		})
	}
}

func TestFetchFlag(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/flags/checkout" {
			t.Errorf("request path = %q, want %q", r.URL.Path, "/flags/checkout")
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("authorization header = %q, want %q", got, "Bearer test-key")
		}
		_, _ = io.WriteString(w, `{"name":"checkout","is_enabled":true}`)
	}))
	defer server.Close()
	t.Setenv("SERVICE_API_KEY", "test-key")

	app := &App{FlagServiceURL: server.URL, HttpClient: server.Client()}
	flag, err := app.fetchFlag("checkout")
	if err != nil {
		t.Fatalf("fetchFlag() error = %v", err)
	}
	if flag.Name != "checkout" || !flag.IsEnabled {
		t.Fatalf("fetchFlag() = %+v, want enabled checkout flag", flag)
	}
}

func TestFetchRule(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rules/checkout" {
			t.Errorf("request path = %q, want %q", r.URL.Path, "/rules/checkout")
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("authorization header = %q, want %q", got, "Bearer test-key")
		}
		_, _ = io.WriteString(w, `{"flag_name":"checkout","is_enabled":true}`)
	}))
	defer server.Close()
	t.Setenv("SERVICE_API_KEY", "test-key")

	app := &App{TargetingServiceURL: server.URL, HttpClient: server.Client()}
	rule, err := app.fetchRule("checkout")
	if err != nil {
		t.Fatalf("fetchRule() error = %v", err)
	}
	if rule.FlagName != "checkout" || !rule.IsEnabled {
		t.Fatalf("fetchRule() = %+v, want enabled checkout rule", rule)
	}
}

func TestFetchServiceReadError(t *testing.T) {
	client := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(errorReader{}),
			Header:     make(http.Header),
		}, nil
	})}

	_, err := fetchService[Flag](client, "http://service.test/flags/checkout", "flag-service", "checkout", "")
	if err == nil {
		t.Fatal("expected a response read error")
	}
}

func TestFetchServiceRequestError(t *testing.T) {
	client := &http.Client{Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("request failure")
	})}

	_, err := fetchService[Flag](client, "http://service.test/flags/checkout", "flag-service", "checkout", "")
	if err == nil {
		t.Fatal("expected a request error")
	}
}

func TestFetchServiceInvalidURL(t *testing.T) {
	_, err := fetchService[Flag](http.DefaultClient, "http://[::1", "flag-service", "checkout", "")
	if err == nil {
		t.Fatal("expected an invalid URL error")
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (roundTripper roundTripperFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return roundTripper(request)
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) {
	return 0, errors.New("read failure")
}
