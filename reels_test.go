package main

import (
	"fmt"
	"testing"
)

func TestReels(t *testing.T) {
	c := start(t)
	r := c.call(200, "POST", "/api/reels", `{"name":"  Prusament  Karton ","weight":193.04}`)
	if r["name"] != "Prusament Karton" || r["weight"] != 193.0 {
		t.Fatal(r)
	}
	for _, body := range []string{`{"name":"","weight":5}`, `{"name":"x","weight":0}`, `{"name":"x","weight":-3}`, `{"name":"x","weight":20000}`, `{"name":"PRUSAMENT karton","weight":200}`} {
		c.call(400, "POST", "/api/reels", body)
	}
	c.call(200, "POST", "/api/reels", `{"id":1,"name":"Prusament Karton","weight":186}`)
	c.call(404, "POST", "/api/reels", `{"id":9,"name":"y","weight":186}`)
	if list := c.call(200, "GET", "/api/state", "")["reels"].([]any); len(list) != 1 || list[0].(map[string]any)["weight"] != 186.0 {
		t.Fatal(list)
	}

	// A spool without an empty weight gets it together with the first weighing.
	c.call(200, "POST", "/api/spools", `{"material_type":"PLA","nominal_weight":1000}`)
	c.call(400, "POST", "/api/spools/1/weight", `{"gross":500}`)
	c.call(400, "POST", "/api/spools/1/weight", `{"gross":500,"empty_spool":-1}`)
	if sp := c.call(200, "POST", "/api/spools/1/weight", `{"gross":686,"empty_spool":186}`); sp["remaining"] != 500.0 || sp["empty_spool"] != 186.0 {
		t.Fatal(sp)
	}
	c.call(200, "DELETE", "/api/reels/1", "")
	c.call(404, "DELETE", "/api/reels/1", "")
	if sp := c.call(200, "POST", "/api/spools/1/weight", fmt.Sprintf(`{"gross":%d}`, 386)); sp["remaining"] != 200.0 {
		t.Fatal("the spool must keep its weight", sp)
	}
}
