package bilibili

import (
	"context"
	"strings"
)

func (c *Client) VideoTags(ctx context.Context, credential Credential, id string) ([]string, error) {
	query, err := videoQuery(id)
	if err != nil {
		return nil, err
	}
	var tags []struct {
		Name string `json:"tag_name"`
	}
	if err := c.get(ctx, "/x/web-interface/view/detail/tag", query, credential, &tags); err != nil {
		return nil, err
	}
	result := make([]string, 0, min(len(tags), 30))
	seen := make(map[string]bool)
	for _, tag := range tags {
		name := strings.TrimSpace(tag.Name)
		if name != "" && len(name) <= 512 && !seen[name] {
			result = append(result, name)
			seen[name] = true
		}
		if len(result) == 30 {
			break
		}
	}
	return result, nil
}
