package bilibili

import (
	"encoding/json"
	"strconv"
	"strings"
)

type UGCSeason struct {
	ID           json.RawMessage `json:"id"`
	MID          json.Number     `json:"mid"`
	Title, Cover string
	Episodes     []ugcEpisode `json:"episodes"`
	Sections     []struct {
		Episodes []ugcEpisode `json:"episodes"`
	} `json:"sections"`
}

type ugcEpisode struct {
	BVID string `json:"bvid"`
}

type SubmissionMembership struct {
	Key, Title, Cover string
	Episode           int
}

func submissionSeasonID(raw json.RawMessage) string {
	var id json.Number
	if json.Unmarshal(raw, &id) != nil {
		return ""
	}
	return positiveNumericID(strings.TrimSpace(id.String()))
}

// SubmissionMembership verifies ownership so that a guest appearance does
// not group a submission into another uploader's collection.
func (v Video) SubmissionMembership(uid int64, listedSeason string) SubmissionMembership {
	if season := v.UGCSeason; season != nil {
		mid, err := strconv.ParseInt(strings.TrimSpace(season.MID.String()), 10, 64)
		if err != nil || mid != uid {
			return SubmissionMembership{}
		}
		if key := submissionSeasonID(season.ID); key != "" {
			membership := SubmissionMembership{Key: key, Title: season.Title, Cover: season.Cover}
			episodes := season.Episodes
			if len(episodes) == 0 {
				for _, section := range season.Sections {
					episodes = append(episodes, section.Episodes...)
				}
			}
			seen := make(map[string]bool, len(episodes))
			for _, episode := range episodes {
				if !ValidBVID(episode.BVID) || seen[episode.BVID] {
					continue
				}
				seen[episode.BVID] = true
				if episode.BVID == v.BVID {
					membership.Episode = len(seen)
					break
				}
			}
			return membership
		}
	}
	if v.Owner.ID == uid {
		return SubmissionMembership{Key: positiveNumericID(listedSeason)}
	}
	return SubmissionMembership{}
}
