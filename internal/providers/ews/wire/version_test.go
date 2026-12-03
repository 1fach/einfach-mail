package wire

import "testing"

func TestServerVersionInfo_Negotiated(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		info ServerVersionInfo
		want Version
	}{
		{name: "token 2007 sp1", info: ServerVersionInfo{Version: "Exchange2007_SP1"}, want: Exchange2007SP1},
		{name: "token 2007 rtm floors to baseline", info: ServerVersionInfo{Version: "Exchange2007"}, want: Exchange2007SP1},
		{name: "token 2010 sp2", info: ServerVersionInfo{Version: "Exchange2010_SP2"}, want: Exchange2010SP2},
		{name: "token 2013", info: ServerVersionInfo{Version: "Exchange2013"}, want: Exchange2013},
		{name: "online V2 token", info: ServerVersionInfo{Version: "V2_68"}, want: Exchange2013SP1},
		{name: "online V2017 token", info: ServerVersionInfo{Version: "V2017_07_11"}, want: Exchange2013SP1},
		{name: "exchange 2016 token", info: ServerVersionInfo{Version: "Exchange2016"}, want: Exchange2013SP1},
		{name: "numeric 2013 sp1 exact", info: ServerVersionInfo{MajorVersion: 15, MajorBuildNumber: 847, MinorBuildNumber: 32}, want: Exchange2013SP1},
		{name: "numeric 2013 cu later build", info: ServerVersionInfo{MajorVersion: 15, MajorBuildNumber: 1497, MinorBuildNumber: 2}, want: Exchange2013SP1},
		{name: "numeric 2013 before sp1", info: ServerVersionInfo{MajorVersion: 15, MajorBuildNumber: 847, MinorBuildNumber: 31}, want: Exchange2013},
		{name: "numeric 2016", info: ServerVersionInfo{MajorVersion: 15, MinorVersion: 1}, want: Exchange2013SP1},
		{name: "numeric 2010 sp3", info: ServerVersionInfo{MajorVersion: 14, MinorVersion: 3}, want: Exchange2010SP2},
		{name: "numeric 2010 sp1", info: ServerVersionInfo{MajorVersion: 14, MinorVersion: 1}, want: Exchange2010SP1},
		{name: "numeric 2007", info: ServerVersionInfo{MajorVersion: 8, MinorVersion: 3}, want: Exchange2007SP1},
		{name: "unknown token falls back to build", info: ServerVersionInfo{Version: "Custom", MajorVersion: 14}, want: Exchange2010},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.info.Negotiated(); got != tt.want {
				t.Fatalf("Negotiated() = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestVersion_LowerStopsAtBaseline(t *testing.T) {
	t.Parallel()
	if Exchange2013SP1.Lower() != Exchange2013 || BaselineVersion.Lower() != BaselineVersion {
		t.Fatal("Lower must step down one schema and stop at the baseline")
	}
}
