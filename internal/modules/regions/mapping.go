package regions

import (
	"fmt"
	"strings"
)

// Assignment is the home country and home region derived from a phone country code.
type Assignment struct {
	HomeCountry string
	HomeRegion  string
}

// Mapper resolves phone country codes to home country and home region.
// The mapping is configurable so regional coverage can change without code changes.
type Mapper struct {
	byCode map[string]Assignment
}

// DefaultMapping returns the built-in dialing-code → country/region map.
// Region codes follow the planned IUQT regions: cn, sg, me, us, latam.
func DefaultMapping() map[string]Assignment {
	return map[string]Assignment{
		"+86":  {HomeCountry: "CN", HomeRegion: "cn"},
		"+852": {HomeCountry: "HK", HomeRegion: "cn"},
		"+853": {HomeCountry: "MO", HomeRegion: "cn"},

		"+65": {HomeCountry: "SG", HomeRegion: "sg"},
		"+60": {HomeCountry: "MY", HomeRegion: "sg"},
		"+62": {HomeCountry: "ID", HomeRegion: "sg"},
		"+66": {HomeCountry: "TH", HomeRegion: "sg"},
		"+84": {HomeCountry: "VN", HomeRegion: "sg"},
		"+63": {HomeCountry: "PH", HomeRegion: "sg"},
		"+91": {HomeCountry: "IN", HomeRegion: "sg"},
		"+92": {HomeCountry: "PK", HomeRegion: "sg"},
		"+94": {HomeCountry: "LK", HomeRegion: "sg"},
		"+880": {HomeCountry: "BD", HomeRegion: "sg"},

		"+971": {HomeCountry: "AE", HomeRegion: "me"},
		"+966": {HomeCountry: "SA", HomeRegion: "me"},
		"+974": {HomeCountry: "QA", HomeRegion: "me"},
		"+973": {HomeCountry: "BH", HomeRegion: "me"},
		"+965": {HomeCountry: "KW", HomeRegion: "me"},
		"+968": {HomeCountry: "OM", HomeRegion: "me"},
		"+962": {HomeCountry: "JO", HomeRegion: "me"},
		"+961": {HomeCountry: "LB", HomeRegion: "me"},
		"+964": {HomeCountry: "IQ", HomeRegion: "me"},
		"+20":  {HomeCountry: "EG", HomeRegion: "me"},
		"+90":  {HomeCountry: "TR", HomeRegion: "me"},

		"+1": {HomeCountry: "US", HomeRegion: "us"},

		"+52": {HomeCountry: "MX", HomeRegion: "latam"},
		"+55": {HomeCountry: "BR", HomeRegion: "latam"},
		"+54": {HomeCountry: "AR", HomeRegion: "latam"},
		"+57": {HomeCountry: "CO", HomeRegion: "latam"},
		"+56": {HomeCountry: "CL", HomeRegion: "latam"},
		"+51": {HomeCountry: "PE", HomeRegion: "latam"},
	}
}

// NewMapper builds a mapper from the provided map.
// Entries from overrides replace matching dialing codes in base.
func NewMapper(base map[string]Assignment, overrides map[string]Assignment) *Mapper {
	byCode := make(map[string]Assignment, len(base)+len(overrides))
	for code, assignment := range base {
		byCode[normalizeCountryCode(code)] = assignment
	}
	for code, assignment := range overrides {
		byCode[normalizeCountryCode(code)] = assignment
	}
	return &Mapper{byCode: byCode}
}

// Resolve returns the home country and region for a phone country code.
func (m *Mapper) Resolve(countryCode string) (Assignment, error) {
	if m == nil {
		return Assignment{}, fmt.Errorf("country-to-region mapper is not configured")
	}
	code := normalizeCountryCode(countryCode)
	assignment, ok := m.byCode[code]
	if !ok {
		return Assignment{}, fmt.Errorf("unsupported country code %q", countryCode)
	}
	return assignment, nil
}

// ParseOverrides parses COUNTRY_REGION_MAP values.
// Format: "+92:PK:sg,+86:CN:cn" (country_code:home_country:home_region).
func ParseOverrides(raw string) (map[string]Assignment, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}

	overrides := make(map[string]Assignment)
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		fields := strings.Split(part, ":")
		if len(fields) != 3 {
			return nil, fmt.Errorf("invalid COUNTRY_REGION_MAP entry %q (want code:country:region)", part)
		}
		code := normalizeCountryCode(fields[0])
		country := strings.ToUpper(strings.TrimSpace(fields[1]))
		region := strings.ToLower(strings.TrimSpace(fields[2]))
		if code == "" || country == "" || region == "" {
			return nil, fmt.Errorf("invalid COUNTRY_REGION_MAP entry %q", part)
		}
		overrides[code] = Assignment{HomeCountry: country, HomeRegion: region}
	}
	return overrides, nil
}

func normalizeCountryCode(code string) string {
	code = strings.TrimSpace(code)
	if code == "" {
		return ""
	}
	if !strings.HasPrefix(code, "+") {
		code = "+" + code
	}
	return code
}
