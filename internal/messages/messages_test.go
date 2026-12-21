package messages

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func sample() Update {
	return Update{
		Equipment: "mixer-1",
		Time:      time.Date(2026, 12, 21, 14, 25, 1, 42_000_000, time.UTC),
		Properties: map[string]string{
			PropState:    StateDone,
			PropJobOrder: "order-1-batch-03-mix",
		},
	}
}

func TestMarshal(t *testing.T) {
	got, err := json.Marshal(sample())
	if err != nil {
		t.Fatal(err)
	}
	want := `{"equipment":"mixer-1","time":"2026-12-21T14:25:01.042Z","properties":{"jobOrder":"order-1-batch-03-mix","state":"done"}}`
	if string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestMarshalConvertsToUTCAndKeepsMilliseconds(t *testing.T) {
	u := sample()
	u.Time = time.Date(2026, 12, 21, 9, 25, 1, 0, time.FixedZone("x", -5*3600))
	got, _ := json.Marshal(u)
	if !strings.Contains(string(got), `"time":"2026-12-21T14:25:01.000Z"`) {
		t.Errorf("got %s", got)
	}
}

func TestRoundTrip(t *testing.T) {
	data, err := json.Marshal(sample())
	if err != nil {
		t.Fatal(err)
	}
	var got Update
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, sample()) {
		t.Errorf("got %+v", got)
	}
}

func TestKey(t *testing.T) {
	if got := string(sample().Key()); got != "mixer-1" {
		t.Errorf("key %q", got)
	}
}

func TestUnmarshalRejects(t *testing.T) {
	cases := map[string]string{
		"not json":         `nope`,
		"unknown field":    `{"equipment":"m","time":"2026-12-21T14:25:01.042Z","properties":{"a":"b"},"extra":1}`,
		"no equipment":     `{"time":"2026-12-21T14:25:01.042Z","properties":{"a":"b"}}`,
		"no time":          `{"equipment":"m","properties":{"a":"b"}}`,
		"bad time":         `{"equipment":"m","time":"yesterday","properties":{"a":"b"}}`,
		"no properties":    `{"equipment":"m","time":"2026-12-21T14:25:01.042Z","properties":{}}`,
		"missing props":    `{"equipment":"m","time":"2026-12-21T14:25:01.042Z"}`,
		"non-string value": `{"equipment":"m","time":"2026-12-21T14:25:01.042Z","properties":{"a":1}}`,
		"empty prop name":  `{"equipment":"m","time":"2026-12-21T14:25:01.042Z","properties":{"":"b"}}`,
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			var u Update
			if err := json.Unmarshal([]byte(in), &u); err == nil {
				t.Errorf("accepted %s as %+v", in, u)
			}
		})
	}
}

func TestMarshalRejectsIncomplete(t *testing.T) {
	for name, u := range map[string]Update{
		"empty":         {},
		"no properties": {Equipment: "m", Time: time.Now()},
	} {
		if _, err := json.Marshal(u); err == nil {
			t.Errorf("%s: marshalled", name)
		}
	}
}
