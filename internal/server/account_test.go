package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	pb "github.com/ghostnet-labs/orchy/gen/go/orchy/v1"
)

func TestTheWholeAccountsCostComesFromAnthropic(t *testing.T) {
	const secret = "sk-ant-admin01-secret"
	s, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	asked, status, leaked := 0, 200, false
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { leaked = true }))
	defer other.Close()
	refreshed := time.Now().UTC().Add(-3 * time.Hour).Truncate(time.Second)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("x-api-key") != secret {
			t.Errorf("%s %s with the wrong key", r.Method, r.URL)
		}
		if r.URL.Path == "/v1/organizations/api_keys" {
			fmt.Fprint(w, `{"data":[{"id":"k1","name":"orchy"},{"id":"k2","name":"print bench"}]}`)
			return
		}
		asked++
		switch {
		case status == 302:
			http.Redirect(w, r, other.URL, 302)
		case status != 200:
			w.WriteHeader(status)
		case r.URL.Query().Get("page") == "": // what costs most comes first
			fmt.Fprintf(w, `{"data":[{"group":{"api_key_id":"k2"},"cost":{"currency":"USD","amount":"1250.000000"}}],"has_more":true,"next_page":"p2","data_refreshed_at":%q}`, refreshed.Format(time.RFC3339))
		default:
			fmt.Fprintf(w, `{"data":[{"group":{"api_key_id":"k1"},"cost":{"currency":"USD","amount":"900.500000"}},{"group":{"api_key_id":null},"cost":{"currency":"USD","amount":"10"}}],"has_more":false,"next_page":null,"data_refreshed_at":%q}`, refreshed.Format(time.RFC3339))
		}
	}))
	defer api.Close()
	s.accountAPI = api.URL
	s.HasAdmin, s.AdminKey = func() bool { return true }, func() (string, error) { return secret, nil }
	r, err := s.CreateRoom("a")
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range []*pb.Event{ // orchy's, after the report's figures end
		{RunId: "1", ActorId: "kai", Body: &pb.Event_RunStarted{RunStarted: &pb.RunStarted{Provider: pb.Provider_PROVIDER_ANTHROPIC}}},
		{RunId: "1", ActorId: "kai", Body: &pb.Event_RunFinished{RunFinished: &pb.RunFinished{Cost: &pb.Money{Micros: 500_000}}}},
	} {
		if _, err := r.Append(t.Context(), ev); err != nil {
			t.Fatal(err)
		}
	}
	look := func(after time.Duration) KeyUsage {
		t.Helper()
		got, err := s.Usage(t.Context(), time.Now().Add(after))
		if err != nil || got[1].Report != nil || got[1].Admin {
			t.Fatalf("%+v %v", got, err)
		}
		if strings.Contains(fmt.Sprintf("%+v", got), secret) {
			t.Error("the key is in what the page is told")
		}
		return got[0]
	}
	u := look(0)
	if u.Report == nil || fmt.Sprintf("%.3f %.2f %v", u.Report.Total, u.Report.Live, u.Report.Keys) != "21.605 0.50 [{print bench 12.5} {orchy 9.005} {without a key 0.1}]" || !u.Report.At.Equal(refreshed) {
		t.Fatalf("%+v: %+v", u.Report, u)
	}
	if look(time.Minute); asked != 2 {
		t.Errorf("asked %d times for one report of two pages", asked)
	}
	// An expired key leaves the last report standing, and says so.
	status = 401
	if u := look(11 * time.Minute); u.Report == nil || !strings.Contains(u.Problem, "expired") {
		t.Errorf("after it expired: %+v", u)
	}
	before := asked
	if look(11*time.Minute + 30*time.Second); asked != before {
		t.Error("asked again at once after a problem")
	}
	if look(12*time.Minute + time.Second); asked != before+1 {
		t.Error("a replaced key would have to wait")
	}
	// The key never follows a redirect.
	status = 302
	if u := look(22 * time.Minute); u.Problem == "" || leaked {
		t.Errorf("redirected: %+v, leaked %v", u, leaked)
	}
}
