package skinrun

import "strings"

// ResPathAllowed is the builder's read allow-list for the operator composer and
// the agent's art probe (rule 7): the home-card portraits, the template's page
// folder, the template's tab pair and the one font. A traversal, an absolute
// path, a sub-folder or any other path is refused.
func ResPathAllowed(relative string, activityID int64) bool {
	unixPath := strings.ReplaceAll(relative, "\\", "/")
	if unixPath == "" || strings.HasPrefix(unixPath, "/") {
		return false
	}
	parts := strings.Split(unixPath, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	if activityID != ActivitySkinConsume {
		return false
	}
	activity := "1149"
	switch {
	case len(parts) == 3 && parts[0] == "images" && parts[1] == "home_card" && strings.HasSuffix(parts[2], ".png"):
		return true
	case len(parts) == 4 && parts[0] == "windows" && parts[1] == "activities" && parts[2] == activity &&
		(strings.HasSuffix(parts[3], ".png") || strings.HasSuffix(parts[3], ".plist")):
		return true
	case len(parts) == 3 && parts[0] == "images" && parts[1] == "activities" &&
		strings.HasPrefix(parts[2], activity) && strings.HasSuffix(parts[2], ".png"):
		return true
	case len(parts) == 2 && parts[0] == "fonts" && parts[1] == "main_font.ttf":
		return true
	}
	return false
}
