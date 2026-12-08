package provider

import "github.com/cplieger/subflux/internal/language"

// Flags is a result's flags: each one the provider sets, or that texts (its
// release name, file name or comment) say as language.ReadFlagsBeside reads
// them beside titles, the queried media's.
func Flags(flagged language.Flags, titles []string, texts ...string) language.Flags {
	read := language.ReadFlagsBeside(titles, texts...)
	return language.Flags{HI: flagged.HI || read.HI, Forced: flagged.Forced || read.Forced}
}
