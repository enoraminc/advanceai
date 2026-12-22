package security

import "strings"

// ssn joins the parts of a made-up number.
func ssn(area, group, serial string) string {
	return strings.Join([]string{area, group, serial}, "-")
}
