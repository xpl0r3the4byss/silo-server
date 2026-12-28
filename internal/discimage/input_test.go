package discimage

import "testing"

func TestFFmpegInputSplitsLongRanges(t *testing.T) {
	const gib = 1 << 30
	url, protocols, err := FFmpegInput("/d.iso", Title{Ranges: []Range{{2048, 2*gib + 4096}, {5 * gib, gib}}})
	want := "concat:subfile,,start,2048,end,1073743872,,:file:/d.iso" +
		"|subfile,,start,1073743872,end,2147485696,,:file:/d.iso" +
		"|subfile,,start,2147485696,end,2147489792,,:file:/d.iso" +
		"|subfile,,start,5368709120,end,6442450944,,:file:/d.iso"
	if err != nil || url != want || protocols != "file,subfile,concat" {
		t.Errorf("%s %s %v, want %s", url, protocols, err, want)
	}
	// Without a way to name the parts, reading from the start still works.
	if url, _, err := FFmpegInput("/a|b.iso", Title{Ranges: []Range{{0, 2 * gib}}}); err != nil || url != "subfile,,start,0,end,2147483648,,:file:/a|b.iso" {
		t.Errorf("%s %v", url, err)
	}
}
