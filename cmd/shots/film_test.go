package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var siteDir = filepath.FromSlash("../../site")

func TestChooseChapters(t *testing.T) {
	all, err := chapters(siteDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ names, want string }{ // want "": refused
		{"", "top look sort copy find file download"}, {"copy", "copy"}, {"download top", "top download"}, {"copy copy", "copy"}, {"copy-tall", ""}, {"program", ""}, {"copy overview", ""},
	} {
		got, err := chooseChapters(all, strings.Fields(c.names))
		if strings.Join(got, " ") != c.want || (err != nil) != (c.want == "") {
			t.Errorf("%q: %v, %v", c.names, got, err)
		}
	}
}

// Every picture of the film in the page's style is one the command takes, and the other way round.
func TestFilmPictures(t *testing.T) {
	all, err := chapters(siteDir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"share.jpg"} // made by hand
	for _, id := range all {
		for _, size := range filmSizes {
			want = append(want, id+size.end+".jpg")
		}
	}
	files, err := os.ReadDir(filepath.Join(siteDir, "img"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range files {
		if strings.HasSuffix(f.Name(), ".jpg") {
			got = append(got, f.Name())
		}
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("in site/img: %v\nin the page: %v", got, want)
	}
}

func TestFilmTask(t *testing.T) {
	for _, c := range []struct {
		task filmTask
		ok   bool
	}{{filmTask{film: true}, true}, {filmTask{film: true, out: "x", names: []string{"copy"}}, true}, {filmTask{film: true, check: true}, true}, {filmTask{film: true, list: true}, true},
		{filmTask{check: true}, false}, {filmTask{film: true, lang: "de"}, false}, {filmTask{film: true, check: true, names: []string{"copy"}}, false},
		{filmTask{film: true, check: true, out: "x"}, false}} {
		if err := c.task.valid(); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c.task, err)
		}
	}
}

func TestSwipes(t *testing.T) {
	step, highest := 1, 1
	for _, g := range swipes(6) {
		step += g.by
		highest = max(highest, step)
	}
	if n := len(swipes(6)); n != 13 || highest != 7 || step != 2 {
		t.Errorf("%d swipes, up to %d, end at %d", n, highest, step)
	}
}
