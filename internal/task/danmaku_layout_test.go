package task

import (
	"strings"
	"testing"

	"biligo/internal/bilibili"
	"biligo/internal/database"
)

func TestDanmakuLayoutUsesConfiguredTracksAndAvoidsCollisions(t *testing.T) {
	width, height := 1920, 1080
	var page bilibili.Page
	page.Dimension.Width, page.Dimension.Height = &width, &height
	layout := database.DanmakuLayout{
		Duration: 6, Font: "Fixture Sans", FontSize: 24, WidthRatio: 1.5, HorizontalGap: 50,
		LaneSize: 36, FloatPercentage: 0.05, BottomPercentage: 0.1, Opacity: 100, Bold: true, Outline: 1.5, TimeOffset: -1,
	}
	items := []bilibili.DanmakuElement{
		{ID: "6", Progress: 9000, Mode: 6, Text: "abcd"},
		{ID: "1", Progress: 500, Mode: 1, Text: "ends before zero"},
		{ID: "2", Progress: 1000, Mode: 1, Text: "abcd"},
		{ID: "3", Progress: 1000, Mode: 1, Text: "abcd"},
		{ID: "4", Progress: 1000, Mode: 6, Text: "would collide"},
		{ID: "5", Progress: 1000, Mode: 4, Text: "fixed bottom"},
		{ID: "7", Progress: 1000, Mode: 4, Text: "fixed bottom second lane"},
	}
	data, count, err := renderDanmakuASS("", page, items, layout)
	if err != nil || count != 5 {
		t.Fatalf("render count = %d (%v)\n%s", count, err, data)
	}
	for _, want := range []string{
		"PlayResX: 1280\nPlayResY: 720",
		`\move(1280,0,-96,0)`,
		"0:00:00.63,0:00:06.63,Float,bsync-dm|3|",
		`\an2\pos(640,720)`,
		`\an2\pos(640,684)`,
		`\move(-96,0,1280,0)`,
	} {
		if !strings.Contains(data, want) {
			t.Fatalf("missing %q from ASS:\n%s", want, data)
		}
	}
	if strings.Contains(data, "ends before zero") || strings.Contains(data, "would collide") {
		t.Fatalf("unexpected overlapping or negative-time events:\n%s", data)
	}
	layout.BottomPercentage = 0
	data, count, err = renderDanmakuASS("", page, items, layout)
	if err != nil || count != 3 || strings.Contains(data, "fixed bottom") {
		t.Fatalf("disabled bottom region: %d (%v)\n%s", count, err, data)
	}
}
