// Package data embeds static JSON catalogs shipped with the API binary.
package data

import _ "embed"

// CountriesJSON is the raw contents of countries.json
// (country_name, country_code, phone_code, flag).
//
//go:embed countries.json
var CountriesJSON []byte
