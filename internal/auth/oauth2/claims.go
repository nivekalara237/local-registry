package oauth2

import (
	"bytes"
	"encoding/json"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/nivekalara237/local-registry/internal/auth"
)

// claimSet is the decoded payload of a JWT. Numbers stay json.Number, so a large exp or a
// numeric claim compared in required-claims keeps its exact text.
type claimSet map[string]any

// decodeClaims decodes the payload of a JWT.
func decodeClaims(payload []byte) (claimSet, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var claims claimSet
	if err := decoder.Decode(&claims); err != nil || claims == nil {
		return nil, refuse("malformed payload")
	}
	return claims, nil
}

// claimValue is a value found at the end of a claim path. inArray tells that it was reached
// through an array: a string read there is one role or one permission, never a list of them.
type claimValue struct {
	value   any
	inArray bool
}

// lookup returns every value at path. A segment applied to an array is applied to each of its
// elements, arrays nested in arrays included: roles.name reads the name of every object of
// roles, as Casdoor writes them. An invalid path, or a missing claim, gives none.
func (claims claimSet) lookup(path string) []claimValue {
	segments, err := auth.ParseClaimPath(path)
	if err != nil {
		return nil
	}
	found := []claimValue{{value: map[string]any(claims)}}
	for _, segment := range segments {
		var next []claimValue
		for _, current := range found {
			for _, object := range objectsIn(current) {
				if child, ok := object.value.(map[string]any)[segment]; ok {
					next = append(next, claimValue{value: child, inArray: object.inArray})
				}
			}
		}
		found = next
	}
	return found
}

// objectsIn returns the objects a segment applies to: found itself when it is an object, or the
// objects of an array, at any depth.
func objectsIn(found claimValue) []claimValue {
	switch typed := found.value.(type) {
	case map[string]any:
		return []claimValue{found}
	case []any:
		var objects []claimValue
		for _, item := range typed {
			objects = append(objects, objectsIn(claimValue{value: item, inArray: true})...)
		}
		return objects
	default:
		return nil
	}
}

// scalarsAt returns the texts of the strings, numbers and booleans at path, those of arrays
// included at any depth. Objects and null are left out.
func (claims claimSet) scalarsAt(path string) []string {
	var texts []string
	var collect func(value any)
	collect = func(value any) {
		if items, isArray := value.([]any); isArray {
			for _, item := range items {
				collect(item)
			}
		} else if text, ok := claimString(value); ok {
			texts = append(texts, text)
		}
	}
	for _, found := range claims.lookup(path) {
		collect(found.value)
	}
	return texts
}

// stringAt returns the only value at path, and how many values the path gives: a claim with
// several values, such as an array of two strings, is ambiguous and gives "".
func (claims claimSet) stringAt(path string) (string, int) {
	if path == "" {
		return "", 0
	}
	texts := claims.scalarsAt(path)
	if len(texts) != 1 {
		return "", len(texts)
	}
	return texts[0], 1
}

// claimString returns a string, a number or a boolean as text; false for anything else.
func claimString(value any) (string, bool) {
	switch typed := value.(type) {
	case string:
		return typed, true
	case json.Number:
		return typed.String(), true
	case bool:
		if typed {
			return "true", true
		}
		return "false", true
	default:
		return "", false
	}
}

// listAt returns the values at path as a list (roles, permissions), whatever form the provider
// gives them:
//   - a string is split on spaces ("openid lr-publish", as the scope claim of OAuth2), unless
//     it was read in an array: there it is one value, spaces included;
//   - a number or a boolean gives its text;
//   - an array gives its strings, numbers and booleans, arrays nested in it included; its
//     objects are left out (name the field to read in the path: roles.name);
//   - an object gives its keys, sorted (the roles of Zitadel);
//   - null, or a missing claim, gives nothing.
//
// A value found twice is kept once.
func (claims claimSet) listAt(path string) []string {
	if path == "" {
		return nil
	}
	var items []string
	add := func(text string) {
		if text != "" && !slices.Contains(items, text) {
			items = append(items, text)
		}
	}
	var collect func(value any, inArray bool)
	collect = func(value any, inArray bool) {
		switch typed := value.(type) {
		case string:
			if inArray {
				add(typed)
				return
			}
			for _, field := range strings.Fields(typed) {
				add(field)
			}
		case []any:
			for _, item := range typed {
				if _, isObject := item.(map[string]any); !isObject {
					collect(item, true)
				}
			}
		case map[string]any:
			for _, key := range slices.Sorted(maps.Keys(typed)) {
				add(key)
			}
		default:
			if text, ok := claimString(value); ok {
				add(text)
			}
		}
	}
	for _, found := range claims.lookup(path) {
		collect(found.value, found.inArray)
	}
	return items
}

// timeAt returns the NumericDate claim name (seconds since 1970), and whether it is present.
// A claim that is not a number is an error.
func (claims claimSet) timeAt(name string) (time.Time, bool, error) {
	value, present := claims[name]
	if !present {
		return time.Time{}, false, nil
	}
	number, ok := value.(json.Number)
	if !ok {
		return time.Time{}, true, refuse(name + " is not a number")
	}
	seconds, err := number.Float64()
	if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) {
		return time.Time{}, true, refuse(name + " is not a number")
	}
	whole, fraction := math.Modf(seconds)
	return time.Unix(int64(whole), int64(fraction*1e9)), true, nil
}

// checkTimes checks exp (required), nbf and iat against now, with skew of tolerance.
func (claims claimSet) checkTimes(now time.Time, skew time.Duration) error {
	expires, present, err := claims.timeAt("exp")
	switch {
	case err != nil:
		return err
	case !present:
		return refuse("exp is missing")
	case now.After(expires.Add(skew)):
		return refuse("expired")
	}
	notBefore, present, err := claims.timeAt("nbf")
	switch {
	case err != nil:
		return err
	case present && now.Add(skew).Before(notBefore):
		return refuse("not valid yet (nbf)")
	}
	issuedAt, present, err := claims.timeAt("iat")
	switch {
	case err != nil:
		return err
	case present && now.Add(skew).Before(issuedAt):
		return refuse("issued in the future (iat)")
	}
	return nil
}

// audiences returns aud, a string or an array of strings, as a list.
func (claims claimSet) audiences() []string {
	var audiences []string
	switch typed := claims["aud"].(type) {
	case string:
		audiences = []string{typed}
	case []any:
		for _, item := range typed {
			if text, ok := item.(string); ok {
				audiences = append(audiences, text)
			}
		}
	}
	return audiences
}

// checkAudience checks that aud holds one of the allowed values.
func (claims claimSet) checkAudience(allowed []string) error {
	for _, audience := range claims.audiences() {
		if slices.Contains(allowed, audience) {
			return nil
		}
	}
	return refuse("audience mismatch")
}

// checkRequired checks each required claim: one of the values at its path (see lookup) must
// equal the required value. The reason names the claim, not its value.
func (claims claimSet) checkRequired(required map[string]string) error {
	paths := make([]string, 0, len(required))
	for path := range required {
		paths = append(paths, path)
	}
	slices.Sort(paths) // the same token always gives the same reason
	for _, path := range paths {
		if slices.Contains(claims.scalarsAt(path), required[path]) {
			continue
		}
		return refuse("required claim " + quoteReason(path) + " does not match")
	}
	return nil
}
