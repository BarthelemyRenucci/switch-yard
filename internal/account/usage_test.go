package account

import (
	"maps"
	"slices"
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
	five, err := FiveHours(`{"accounts":[{"number":3,"usage":{"fiveHour":{"pct":7},"sevenDay":{"pct":90}}},{"number":1,"usage":{"sevenDay":{"pct":90}}},
		{"number":2,"usage":null,"lastGoodUsage":{"fiveHour":{"pct":40}},"lastGoodAgeSeconds":60},{"number":4,"lastGoodUsage":{"fiveHour":{"pct":40}},"lastGoodAgeSeconds":7200}]}`)
	if want := []FiveHour{{1, 0, false}, {2, 40, true}, {3, 7, true}, {4, 0, false}}; err != nil || !slices.Equal(five, want) {
		t.Errorf("got %v, %v", five, err)
	}
	const reset = `{"accounts":[
		{"number":1,"lastGoodUsage":{"fiveHour":{"pct":95,"resetsAt":"2020-01-01T10:00:00.123456+00:00"},"sevenDay":{"pct":20,"resetsAt":"2999-01-01T00:00:00Z"}},"lastGoodAgeSeconds":60},
		{"number":2,"usage":{"fiveHour":{"pct":30,"resetsAt":"2999-01-01T00:00:00+00:00"}}},
		{"number":3,"usage":{"fiveHour":{"pct":0,"resetsAt":null}}}]}`
	five, err = FiveHours(reset)
	if want := []FiveHour{{1, 0, false}, {2, 30, true}, {3, 0, true}}; err != nil || !slices.Equal(five, want) {
		t.Errorf("after a reset: got %v, %v", five, err)
	}
	got, err = Usage(reset)
	if want := map[int]float64{1: 20, 2: 30, 3: 0}; err != nil || !maps.Equal(got, want) {
		t.Errorf("after a reset: got %v, %v", got, err)
	}
	if _, err := FiveHours("Error"); err == nil {
		t.Error("want an error")
	}
	if _, err := Usage("Error"); err == nil {
		t.Error("want an error")
	}
}
