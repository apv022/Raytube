package canon

import "testing"

func TestJSON(t *testing.T) {
	got, err := JSON([]byte(` {"b": 1, "a": {"y": [1, 2.50, "x<&>"], "x": null}, "c": true} `))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"a":{"x":null,"y":[1,2.50,"x<&>"]},"b":1,"c":true}`
	if string(got) != want {
		t.Fatalf("got %s want %s", got, want)
	}
	if _, err := JSON([]byte(`{"a":1,"a":2}`)); err == nil {
		t.Fatal("duplicate key accepted")
	}
	if _, err := JSON([]byte(`{"a":{"b":1,"b":1}}`)); err == nil {
		t.Fatal("nested duplicate key accepted")
	}
	if _, err := JSON([]byte(`{"a":1} {}`)); err == nil {
		t.Fatal("trailing data accepted")
	}
	if _, err := JSON([]byte(`{"a":"b","c":["a","a"]}`)); err != nil {
		t.Fatal(err)
	}
}
