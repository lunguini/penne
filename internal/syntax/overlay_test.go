package syntax

import (
	"reflect"
	"testing"
)

func TestOverlay(t *testing.T) {
	t.Parallel()
	base := []Span{{Start: 0, End: 4, Kind: KindKeyword}, {Start: 5, End: 9, Kind: KindType}, {Start: 10, End: 12, Kind: KindFunction}, {Start: 13, End: 15, Kind: KindPunctuation}}
	tests := []struct {
		name string
		over []Span
		want []Span
	}{
		{"nothing", nil, base},
		{"whole span", []Span{{Start: 5, End: 9, Kind: KindVariable}}, []Span{{0, 4, KindKeyword}, {5, 9, KindVariable}, {10, 12, KindFunction}, {13, 15, KindPunctuation}}},
		{"inside a span", []Span{{Start: 6, End: 8, Kind: KindParameter}}, []Span{{0, 4, KindKeyword}, {5, 6, KindType}, {6, 8, KindParameter}, {8, 9, KindType}, {10, 12, KindFunction}, {13, 15, KindPunctuation}}},
		{"across spans", []Span{{Start: 8, End: 11, Kind: KindMethod}}, []Span{{0, 4, KindKeyword}, {5, 8, KindType}, {8, 11, KindMethod}, {11, 12, KindFunction}, {13, 15, KindPunctuation}}},
		{"over plain text", []Span{{Start: 4, End: 5, Kind: KindProperty}}, []Span{{0, 4, KindKeyword}, {4, 5, KindProperty}, {5, 9, KindType}, {10, 12, KindFunction}, {13, 15, KindPunctuation}}},
		{"overlapping over, later wins", []Span{{Start: 5, End: 9, Kind: KindVariable}, {Start: 7, End: 11, Kind: KindConstant}}, []Span{{0, 4, KindKeyword}, {5, 7, KindVariable}, {7, 11, KindConstant}, {11, 12, KindFunction}, {13, 15, KindPunctuation}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := Overlay(base, tc.over); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Overlay = %+v, want %+v", got, tc.want)
			}
		})
	}
}
