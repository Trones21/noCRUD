package nocrud

import (
	"reflect"
	"testing"
)

func TestMatch(t *testing.T) {
	flows := []Flow{{Name: "pitch"}, {Name: "pitch_lock_after_interactions"}, {Name: "seed_pitches"}, {Name: "vote"}, {Name: "actor"}}

	cases := []struct {
		name             string
		include, exclude []string
		want             []string
	}{
		{"no patterns keeps everything", nil, nil, []string{"pitch", "pitch_lock_after_interactions", "seed_pitches", "vote", "actor"}},
		{"matches anywhere in the name", []string{"pitch"}, nil, []string{"pitch", "pitch_lock_after_interactions", "seed_pitches"}},
		{"anchors select exactly", []string{"^pitch$"}, nil, []string{"pitch"}},
		{"alternation", []string{"^pitch$|vote"}, nil, []string{"pitch", "vote"}},
		{"several patterns are OR'd", []string{"^pitch$", "actor"}, nil, []string{"pitch", "actor"}},
		{"exclude wins over include", []string{"pitch"}, []string{"seed", "lock"}, []string{"pitch"}},
		{"exclude alone filters everything", nil, []string{"pitch"}, []string{"vote", "actor"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Match(flows, c.include, c.exclude)
			if err != nil {
				t.Fatal(err)
			}
			names := Names(got)
			if len(names) == 0 {
				names = []string{}
			}
			if !reflect.DeepEqual(names, c.want) {
				t.Errorf("got %v, want %v", names, c.want)
			}
		})
	}
}

func TestMatchRejectsBadPattern(t *testing.T) {
	if _, err := Match(nil, []string{"("}, nil); err == nil {
		t.Error("an invalid regex should be an error, not an empty selection")
	}
}
