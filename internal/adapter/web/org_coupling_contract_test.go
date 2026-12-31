package web

import (
	"encoding/json"
	"testing"

	"github.com/sayaya1090/nerv/internal/app"
)

func TestCouplingContract(t *testing.T) {
	domains := []app.OrgDomainSummary{{DomainID: "private:a", CaseRefs: []string{"first", "second"}}, {DomainID: "private:b", CaseRefs: []string{"first"}}}
	projection, refs := projectCoupling(domains)
	raw, _ := json.Marshal(projection)
	if string(raw) != `{"v":1,"domains":[[0,1],[0]]}` {
		t.Fatalf("unexpected projection %s", raw)
	}
	const pair = `{"a":0,"b":1,"ab":0.5,"ba":1,"cases":[0]}`
	decode := func(list string) ([]app.OrgCouplingPair, error) {
		return decodeCoupling([]byte(`{"v":1,"pairs":`+list+`}`), domains, projection, refs)
	}
	got, err := decode("[" + pair + "]")
	if err != nil || len(got) != 1 || got[0].CaseRefs[0] != "first" || got[0].FromDomain != "private:a" {
		t.Fatal(got, err)
	}
	for _, bad := range []string{"[]", "null", "[" + pair + "," + pair + "]", `[{"a":0,"b":1,"ab":0.5,"ba":1,"cases":[null]}]`, `[{"a":0,"b":1,"ab":0.5,"ba":1,"cases":[1]}]`, `[{"a":0,"b":1,"ab":0.5,"cases":[0]}]`, `[{"a":0,"b":1,"ab":0,"ba":1,"cases":[0]}]`, `[{"a":0,"b":2,"ab":0.5,"ba":1,"cases":[0]}]`} {
		if _, err := decode(bad); err == nil {
			t.Errorf("accepted incomplete or inconsistent analysis %s", bad)
		}
	}
}
