package server

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
	"github.com/Autumn-27/artex/sandbox"
)

func TestCheckTaskScopeInputRefusesNeverAndBroadPrefixes(t *testing.T) {
	refused := []struct{ kind, value string }{
		{"cidr", "0.0.0.0/0"},
		{"cidr", "::/0"},
		{"cidr", "1.0.0.0/7"},
		{"cidr", "2000::/3"},
		{"cidr", "2600::/15"},
		{"cidr", "::ffff:0.0.0.0/96"},
		{"ip", "127.0.0.1"},
		{"ip", "127.0.0.1:8080"},
		{"ip", "[::1]:80"},
		{"ip", "::ffff:127.0.0.1"},
		{"ip", "0.0.0.0"},
		{"ip", "169.254.169.254"},
		{"ip", "fd00:ec2::254"},
		{"ip", "100.100.100.200"},
		{"ip", "168.63.129.16"},
		{"cidr", "127.0.0.0/8"},
		{"cidr", "169.254.0.0/16"},
		{"cidr", "100.64.0.0/10"},
		{"cidr", "fe80::/10"},
		{"cidr", "64:ff9b::/96"},        // NAT64 of every IPv4 address
		{"cidr", "64:ff9b::7f00:0/104"}, // NAT64 of 127.0.0.0/8
		{"cidr", "126.0.0.0/7"},         // overlaps 127.0.0.0/8
	}
	for _, c := range refused {
		if err := checkTaskScopeInput(c.kind, c.value); err == nil {
			t.Errorf("checkTaskScopeInput(%s, %s) accepted", c.kind, c.value)
		}
	}
	accepted := []struct{ kind, value string }{
		{"cidr", "10.0.0.0/8"},
		{"cidr", "192.168.1.0/24"},
		{"cidr", "172.16.0.0/12"},
		{"cidr", "11.0.0.0/8"},
		{"cidr", "2600::/16"},
		{"ip", "198.51.100.7"},
		{"ip", "198.51.100.7:443"},
		{"ip", "2001:db8::1"},
		{"cidr", "64:ff9b::cb00:7100/120"}, // NAT64 of a public range
		{"subdomain", "localhost"},         // not an IP kind
		{"cidr", "not-a-cidr"},             // left to the store
	}
	for _, c := range accepted {
		if err := checkTaskScopeInput(c.kind, c.value); err != nil {
			t.Errorf("checkTaskScopeInput(%s, %s): %v", c.kind, c.value, err)
		}
	}
}

func TestCheckCompanyScopeInputsRefusesNeverAndBroadPrefixes(t *testing.T) {
	err := checkCompanyScopeInputs([]db.ScopeInput{
		{Value: "example.com"},
		{Value: "198.51.100.0/24"},
		{Kind: "cidr", Value: "0.0.0.0/0"}, // the store's own /16 floor refuses it as invalid
		{Value: "169.254.169.254"},
		{Kind: "cidr", Value: "127.0.0.0/16"},
		{Value: "acme keyword"},
	})
	if err == nil || !strings.Contains(err.Error(), "127.0.0.0/16") || !strings.Contains(err.Error(), "169.254.169.254/32") {
		t.Fatalf("checkCompanyScopeInputs: %v", err)
	}
	if err := checkCompanyScopeInputs([]db.ScopeInput{{Value: "example.com"}, {Value: "10.0.0.0/8"}, {Kind: "ip", Value: "2001:db8::1"}}); err != nil {
		t.Fatalf("checkCompanyScopeInputs refused safe rules: %v", err)
	}
}

// The operator scope API answers 400 for a refused prefix and writes nothing.
func TestTaskScopeAddRefusesNeverAndBroadPrefixes(t *testing.T) {
	f := newCompanyEgressFixture(t)
	task, err := f.m.CreateTask("scope guard", "owned fixture", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	tid, _ := strconv.ParseInt(task.ID, 10, 64)
	t.Cleanup(func() { _ = f.pg.DeleteTask(tid) })
	post := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/tasks/"+task.ID+"/scope", strings.NewReader(body))
		r.SetPathValue("id", task.ID)
		w := httptest.NewRecorder()
		f.s.taskScopeAdd(w, r)
		return w
	}
	for _, body := range []string{
		`{"kind":"cidr","value":"0.0.0.0/0"}`,
		`{"kind":"cidr","value":"::/0"}`,
		`{"kind":"ip","value":"127.0.0.1"}`,
		`{"kind":"ip","value":"169.254.169.254"}`,
		`{"kind":"cidr","value":"4.0.0.0/6"}`,
	} {
		if w := post(body); w.Code != http.StatusBadRequest {
			t.Fatalf("POST %s: %d %s", body, w.Code, w.Body)
		}
	}
	if rows, err := f.as.ListTaskScope(tid); err != nil || len(rows) != 0 {
		t.Fatalf("refused scope written: %+v %v", rows, err)
	}
	if w := post(`{"kind":"cidr","value":"198.51.100.0/24"}`); w.Code != http.StatusOK {
		t.Fatalf("POST safe CIDR: %d %s", w.Code, w.Body)
	}
}

// K1: in Kubernetes an operator scope may not overlap the cluster's own ranges.
func TestCheckTaskScopeInputRefusesClusterCIDRs(t *testing.T) {
	restore, err := sandbox.SetPanelClusterCIDRs([]string{"10.42.0.0/16", "10.43.0.0/16", "34.118.224.1/32"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restore)
	for _, c := range []struct{ kind, value string }{
		{"cidr", "10.0.0.0/8"}, {"cidr", "10.43.0.0/24"}, {"ip", "10.42.1.9"}, {"ip", "34.118.224.1"},
	} {
		if err := checkTaskScopeInput(c.kind, c.value); err == nil || !strings.Contains(err.Error(), "cluster") {
			t.Errorf("checkTaskScopeInput(%s, %s) = %v, want a cluster refusal", c.kind, c.value, err)
		}
	}
	for _, c := range []struct{ kind, value string }{{"cidr", "10.44.0.0/16"}, {"ip", "34.118.224.2"}} {
		if err := checkTaskScopeInput(c.kind, c.value); err != nil {
			t.Errorf("checkTaskScopeInput(%s, %s) refused: %v", c.kind, c.value, err)
		}
	}
	if err := checkCompanyScopeInputs([]db.ScopeInput{{Kind: "cidr", Value: "10.42.0.0/20"}}); err == nil {
		t.Error("company scope overlapping the cluster accepted")
	}
}
