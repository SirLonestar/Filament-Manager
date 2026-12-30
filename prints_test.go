package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestPrints(t *testing.T) {
	c := start(t)
	for _, weight := range []string{`,"remaining":100`, `,"remaining":20`, ``} {
		c.call(200, "POST", "/api/spools", `{"material_type":"PLA"`+weight+`}`)
	}
	for i, n := range []string{"1", "2", "3"} {
		c.call(200, "PUT", "/api/tools/"+n, `{"spool_id":`+string(rune('1'+i))+`}`)
	}
	check := func() string {
		b, _ := json.Marshal(c.call(200, "POST", "/api/prints/check?name=Teil.gcode", "; filament used [g] = 30, 25.04, 1, 0.01, 2\n"))
		return string(b)
	}
	got := check()
	for _, want := range []string{`"name":"Teil"`, `"after":70`, `"after":-5`, `{"after":null,"grams":1,"noted":0,"remaining":null,"spool_id":3,"tool":3},{"after":null,"grams":2,"noted":0,"remaining":null,"spool_id":0,"tool":5}`} {
		if !strings.Contains(got, want) {
			t.Fatalf("%s missing in %s", want, got)
		}
	}
	c.call(400, "POST", "/api/prints", `{"name":"x","rows":[{"tool":5,"spool_id":0,"grams":2}]}`)
	c.call(400, "POST", "/api/prints", `{"name":"x","rows":[{"tool":1,"spool_id":1,"grams":-2}]}`)
	c.call(200, "POST", "/api/prints", `{"name":"Teil","rows":[{"tool":1,"spool_id":1,"grams":30},{"tool":2,"spool_id":2,"grams":25},{"tool":3,"spool_id":3,"grams":1},{"tool":4,"spool_id":1,"grams":5}]}`)
	if got := check(); !strings.Contains(got, `{"after":35,"grams":30,"noted":35,`) {
		t.Fatal(got)
	}
	if list, _ := c.app.printState(); len(list) != 1 || list[0].Rows[0].Weighed {
		t.Fatal(list)
	}
	c.call(200, "POST", "/api/prints/1/deduct", `{"spools":[1,2,3]}`)
	for id, want := range map[int64]float64{1: 65, 2: 0} {
		if sp, _ := c.app.store.Spool(id); *sp.Remaining != want {
			t.Fatal(id, *sp.Remaining)
		}
	}
	if w, _ := c.app.store.Weights(1); w[0].Source != "Druck" {
		t.Fatal(w)
	}
	c.call(404, "POST", "/api/prints/1/deduct", `{"spools":[1]}`) // never twice

	// A spool that was weighed in the meantime is marked.
	c.call(200, "POST", "/api/prints", `{"rows":[{"tool":1,"spool_id":1,"grams":5}]}`)
	time.Sleep(1100 * time.Millisecond)
	c.call(200, "POST", "/api/spools/1/weight", `{"net":50}`)
	if list, _ := c.app.printState(); len(list) != 1 || !list[0].Rows[0].Weighed {
		t.Fatal(list)
	}
	c.call(200, "DELETE", "/api/prints/2", "")
}
