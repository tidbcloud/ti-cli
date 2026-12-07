package fs

import (
	"encoding/json"
	"strings"
	"testing"
)

// drive9MediaStatJSON is the stat payload a media-probing Drive9 companion
// returns: the classification, the birth time and the probe object.
const drive9MediaStatJSON = `{
	"size": 4096,
	"isdir": false,
	"revision": 2,
	"mtime": 1700000000,
	"btime": 1690000000,
	"content_type": "video/mp4",
	"file_type": "video",
	"semantic_text": "",
	"media": {
		"file_type": "video",
		"container": "mov,mp4,m4a,3gp,3g2,mj2",
		"format": "QuickTime / MOV",
		"duration_seconds": 2.5,
		"start_seconds": 0,
		"end_seconds": 2.5,
		"width": 320,
		"height": 240,
		"resolution": "320x240",
		"aspect_ratio": "4:3",
		"frame_rate": 29.97002997002997,
		"bit_rate": 128000,
		"has_video": true,
		"has_audio": true,
		"streams": [
			{"index": 0, "type": "video", "codec": "h264", "profile": "Main", "width": 320, "height": 240, "resolution": "320x240", "aspect_ratio": "4:3", "frame_rate": 29.97002997002997, "bit_rate": 100000},
			{"index": 1, "type": "audio", "codec": "aac", "language": "eng", "sample_rate": 44100, "channels": 2}
		]
	},
	"tags": {}
}`

func TestDescribeFileResultCarriesDrive9MediaMetadata(t *testing.T) {
	var metadata drive9StatMetadata
	if err := json.Unmarshal([]byte(drive9MediaStatJSON), &metadata); err != nil {
		t.Fatalf("decode companion stat: %v", err)
	}
	result := describeFileResult("/media/clip.mp4", metadata)

	if result.FileType != "video" {
		t.Fatalf("file_type = %q, want video", result.FileType)
	}
	if result.Btime == nil || *result.Btime != 1690000000 {
		t.Fatalf("btime = %v, want 1690000000", result.Btime)
	}
	if result.Media == nil || result.Media.Container != "mov,mp4,m4a,3gp,3g2,mj2" {
		t.Fatalf("media = %+v", result.Media)
	}
	if result.Media.DurationSeconds == nil || *result.Media.DurationSeconds != 2.5 || result.Media.Resolution != "320x240" || result.Media.FrameRate == nil {
		t.Fatalf("media scalars = %+v", result.Media)
	}
	if len(result.Media.Streams) != 2 || result.Media.Streams[1].Type != "audio" || result.Media.Streams[1].Channels == nil || *result.Media.Streams[1].Channels != 2 {
		t.Fatalf("media streams = %+v", result.Media.Streams)
	}

	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("encode result: %v", err)
	}
	for _, want := range []string{`"file_type":"video"`, `"btime":1690000000`, `"media":{`, `"container":"mov,mp4,m4a,3gp,3g2,mj2"`, `"resolution":"320x240"`} {
		if !strings.Contains(string(encoded), want) {
			t.Fatalf("encoded result missing %s: %s", want, encoded)
		}
	}

	human := result.Human()
	for _, want := range []string{
		"File type: video",
		"Created: 2023-07-22T04:26:40Z",
		"Media: mov,mp4,m4a,3gp,3g2,mj2, 320x240, 4:3, 2.5s, 29.97 fps, 128000 bps",
		"Tracks: video h264 Main 320x240 29.97 fps; audio eng aac 44100 Hz 2 ch",
	} {
		if !strings.Contains(human, want) {
			t.Fatalf("human output missing %q:\n%s", want, human)
		}
	}
}

func TestDescribeFileHumanNamesAProbeClassificationThatDiffers(t *testing.T) {
	// A video/mp4 that carries only an audio track: the stored content type says
	// video, the probe says audio, and the reader has to see both.
	result := describeFileResult("/audio-track.mp4", drive9StatMetadata{
		ContentType: "video/mp4",
		FileType:    "video",
		Media:       &DescribeFileMedia{FileType: "audio", Container: "mp4", HasAudio: true},
	})
	human := result.Human()
	if !strings.Contains(human, "File type: video") || !strings.Contains(human, "Probe type: audio") {
		t.Fatalf("human output = %q, want both classifications", human)
	}
}

func TestDescribeFileResultWithoutMediaKeepsTheLegacyOutput(t *testing.T) {
	result := describeFileResult("/note.txt", drive9StatMetadata{Size: 3, ContentType: "text/plain", Mtime: int64Ptr(1700000000)})
	if result.FileType != "" || result.Btime != nil || result.Media != nil {
		t.Fatalf("result = %+v, want no classification or media", result)
	}
	human := result.Human()
	for _, unwanted := range []string{"File type:", "Created:", "Media:", "Tracks:"} {
		if strings.Contains(human, unwanted) {
			t.Fatalf("legacy human output gained %q:\n%s", unwanted, human)
		}
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatalf("encode result: %v", err)
	}
	for _, unwanted := range []string{"file_type", "btime", "media"} {
		if strings.Contains(string(encoded), unwanted) {
			t.Fatalf("legacy JSON gained %q: %s", unwanted, encoded)
		}
	}
}

func TestDescribeFileMediaOmitsWhatTheContainerDidNotReport(t *testing.T) {
	media := DescribeFileMedia{Container: "png_pipe", Resolution: "4x3", Streams: []DescribeFileMediaStream{{Index: 0, Type: "video", Codec: "png"}}}
	if summary := media.Summary(); summary != "png_pipe, 4x3" {
		t.Fatalf("summary = %q, want no duration or bit rate", summary)
	}
	if tracks := media.Tracks(); tracks != "video png" {
		t.Fatalf("tracks = %q", tracks)
	}
	if empty := (DescribeFileMedia{}).Summary(); empty != "" {
		t.Fatalf("empty summary = %q", empty)
	}
}

func int64Ptr(value int64) *int64 { return &value }
