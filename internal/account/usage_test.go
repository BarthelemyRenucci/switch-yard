package account

import (
	"maps"
	"testing"
)

func TestUsage(t *testing.T) {
	got, err := Usage(`{"schemaVersion":1,"accounts":[
		{"number":1,"usage":{"fiveHour":{"pct":12.5},"sevenDay":{"pct":90}},"lastGoodUsage":{"fiveHour":{"pct":99}}},
		{"number":2,"usage":null,"lastGoodUsage":{"fiveHour":{"pct":40},"sevenDay":{"pct":3}}},
		{"number":3,"usage":null},{"number":5,"lastGoodUsage":{"fiveHour":{"pct":99}},"lastGoodAgeSeconds":7200},
		{"number":6,"usage":{"fiveHour":{"pct":null},"sevenDay":null},"lastGoodUsage":{"sevenDay":{"pct":50}},"lastGoodAgeSeconds":60},{"number":4,"usage":{}}]}`)
	if want := map[int]float64{1: 90, 2: 40, 6: 50}; err != nil || !maps.Equal(got, want) {
		t.Errorf("got %v, %v", got, err)
	}
	if _, err := Usage("Error"); err == nil {
		t.Error("want an error")
	}
}
