package models

import "testing"

func TestFormatDisplayName(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "standard", in: "Jonathan BECKER", want: "JBE - Jonathan BECKER"},
		{name: "lowercase", in: "jonathan becker", want: "JBE - jonathan becker"},
		{name: "extra_spaces", in: "  Jonathan   BECKER  ", want: "JBE - Jonathan   BECKER"},
		{name: "single_word", in: "admin", want: "admin"},
		{name: "single_word_trimmed", in: "  Alice  ", want: "Alice"},
		{name: "empty", in: "   ", want: ""},
		{name: "multi_word", in: "Marie De Gaulle", want: "MGA - Marie De Gaulle"},
		{name: "hyphenated_first", in: "Jean-Luc BECKER", want: "JBE - Jean-Luc BECKER"},
		{name: "short_last", in: "Luc A", want: "LA - Luc A"},
		{name: "utf8_accents", in: "Élodie Çelik", want: "ECE - Élodie Çelik"},
		{name: "externe_suffix", in: "Bertrand PERRIN (EXTERNE)", want: "BPE - Bertrand PERRIN (EXTERNE)"},
		{name: "paren_with_dash", in: "Jean DUPONT (Prestataire - Capgemini)", want: "JDU - Jean DUPONT (Prestataire - Capgemini)"},
		{name: "brackets_ext", in: "Jean DUPONT [EXT]", want: "JDU - Jean DUPONT [EXT]"},
		{name: "paren_prefix", in: "(EXT) Bertrand PERRIN", want: "BPE - (EXT) Bertrand PERRIN"},
		{name: "dash_suffix", in: "Jean DUPONT - Externe", want: "JDU - Jean DUPONT - Externe"},
		{name: "apostrophe_last", in: "Kevin O'CONNOR", want: "KOC - Kevin O'CONNOR"},
		{name: "multi_word_externe", in: "Marie DE GAULLE (EXTERNE)", want: "MGA - Marie DE GAULLE (EXTERNE)"},
		{name: "single_word_externe", in: "admin (EXTERNE)", want: "admin (EXTERNE)"},
		{name: "punctuation_token", in: "Jean / DUPONT", want: "JDU - Jean / DUPONT"},
		{name: "scandinavian_ø", in: "Øyvind Løkke", want: "OLO - Øyvind Løkke"},
		{name: "ligature_œ", in: "Léo Œhlenschläger", want: "LOE - Léo Œhlenschläger"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatDisplayName(tc.in); got != tc.want {
				t.Errorf("FormatDisplayName(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
