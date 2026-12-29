package winvpn

import (
	"errors"
	"testing"

	"golang.org/x/sys/windows"
)

func TestCardGetsANewIDWhenWindowsRefusesTheOldOne(t *testing.T) {
	usual := cardGUID
	defer func() { cardGUID = usual }()
	refused := errors.New("refused")
	for _, c := range []struct {
		name             string
		works            int // the try that works, 0 for none
		tries, removals  int
		keepsTheUsualOne bool
	}{
		{"works", 1, 1, 0, true},
		{"leftovers of the old ID", 2, 2, 0, false},
		{"broken driver", 3, 3, 1, false},
		{"nothing helps", 0, 3, 1, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			cardGUID = usual
			var ids []windows.GUID
			removals := 0
			_, err := createCard(func(id *windows.GUID) (int, error) {
				ids = append(ids, *id)
				if len(ids) == c.works {
					return 1, nil
				}
				return 0, refused
			}, func() error { removals++; return nil })
			if (err == nil) != (c.works > 0) || len(ids) != c.tries || removals != c.removals {
				t.Fatalf("%d tries, %d driver removals, %v", len(ids), removals, err)
			}
			if ids[0] != usual || len(ids) > 1 && ids[1] == usual {
				t.Fatalf("wrong IDs: %v", ids)
			}
			if (cardGUID == usual) != c.keepsTheUsualOne {
				t.Fatalf("the next card would get %v", cardGUID)
			}
		})
	}
}
