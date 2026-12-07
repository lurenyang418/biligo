package bilibili

import "strings"

type StreamFilter struct {
	VideoMaxQuality string   `json:"video_max_quality"`
	VideoMinQuality string   `json:"video_min_quality"`
	AudioMaxQuality string   `json:"audio_max_quality"`
	AudioMinQuality string   `json:"audio_min_quality"`
	Codecs          []string `json:"codecs"`
	NoDolbyVideo    *bool    `json:"no_dolby_video"`
	NoDolbyAudio    *bool    `json:"no_dolby_audio"`
	NoHDR           *bool    `json:"no_hdr"`
	NoHiRes         *bool    `json:"no_hires"`
}

var videoQualities = map[string]int{"Quality360p": 16, "Quality480p": 32, "Quality720p": 64, "Quality1080p": 80,
	"Quality1080pPLUS": 112, "Quality1080p60": 116, "Quality4k": 120, "QualityHdr": 125, "QualityDolby": 126, "Quality8k": 127}
var audioQualities = map[string]int{"Quality64k": 30216, "Quality132k": 30232, "Quality192k": 30280,
	"QualityDolby": 30250, "QualityHiRES": 30251, "QualityDolbyBangumi": 30255}

func audioRank(q int) int {
	switch q {
	case 30250, 30251, 30255:
		return q + 40
	}
	return q
}

func ChooseStream(streams []Rendition, filter *StreamFilter, video bool) (Rendition, bool) {
	var best Rendition
	bestScore, bestCodec := -1, 0
	for _, stream := range streams {
		quality, codecRank, allowed := filter.Rank(stream, video)
		if !allowed {
			continue
		}
		if bestScore < quality || bestScore == quality && (codecRank > bestCodec || codecRank == bestCodec && stream.Bandwidth > best.Bandwidth) {
			best, bestScore, bestCodec = stream, quality, codecRank
		}
	}
	return best, bestScore >= 0
}

func (filter *StreamFilter) Rank(stream Rendition, video bool) (int, int, bool) {
	quality := stream.Quality
	codecRank := 0
	if video {
		codec := map[int]string{7: "AVC", 12: "HEV", 13: "AV1"}[stream.CodecID]
		if codec == "" {
			lower := strings.ToLower(stream.Codec)
			for _, prefix := range []struct{ source, name string }{{"avc", "AVC"}, {"hev", "HEV"}, {"hvc", "HEV"}, {"av01", "AV1"}} {
				if strings.HasPrefix(lower, prefix.source) {
					codec = prefix.name
					break
				}
			}
		}
		if codec == "" {
			return 0, 0, false
		}
		preferences := []string{"AVC", "HEV", "AV1"}
		if filter != nil {
			preferences = filter.Codecs
			if quality < videoQualities[filter.VideoMinQuality] || quality > videoQualities[filter.VideoMaxQuality] ||
				quality == 125 && *filter.NoHDR || quality == 126 && *filter.NoDolbyVideo {
				return 0, 0, false
			}
		}
		for i, preferred := range preferences {
			if codec == preferred {
				codecRank = len(preferences) - i
				break
			}
		}
		if codecRank == 0 {
			return 0, 0, false
		}
	} else {
		quality = audioRank(quality)
		if filter != nil && (quality < audioRank(audioQualities[filter.AudioMinQuality]) ||
			quality > audioRank(audioQualities[filter.AudioMaxQuality]) ||
			stream.Quality == 30251 && *filter.NoHiRes ||
			(stream.Quality == 30250 || stream.Quality == 30255) && *filter.NoDolbyAudio) {
			return 0, 0, false
		}
	}
	return quality, codecRank, true
}

func DefaultStreamFilter() StreamFilter {
	return StreamFilter{
		VideoMinQuality: "Quality360p", VideoMaxQuality: "Quality8k",
		AudioMinQuality: "Quality64k", AudioMaxQuality: "QualityHiRES",
		Codecs: []string{"AVC", "HEV", "AV1"}, NoHDR: new(bool), NoHiRes: new(bool),
		NoDolbyVideo: new(bool), NoDolbyAudio: new(bool),
	}
}

func (f StreamFilter) Valid() bool {
	minVideo, minVideoOK := videoQualities[f.VideoMinQuality]
	maxVideo, maxVideoOK := videoQualities[f.VideoMaxQuality]
	minAudio, minAudioOK := audioQualities[f.AudioMinQuality]
	maxAudio, maxAudioOK := audioQualities[f.AudioMaxQuality]
	if !minVideoOK || !maxVideoOK || !minAudioOK || !maxAudioOK || minVideo > maxVideo ||
		audioRank(minAudio) > audioRank(maxAudio) || f.Codecs == nil ||
		f.NoDolbyVideo == nil || f.NoDolbyAudio == nil || f.NoHDR == nil || f.NoHiRes == nil {
		return false
	}
	for _, codec := range f.Codecs {
		if codec != "AVC" && codec != "HEV" && codec != "AV1" {
			return false
		}
	}
	return true
}
