package leak

import "testing"

func TestRewrite(t *testing.T) {
	for _, c := range []struct {
		name, goos, in, want string
		temps                []string
		links                []Link
		home                 string
	}{
		{name: "link becomes the root, the rest the home", goos: "linux", temps: []string{"/t/home"}, links: []Link{{Rel: ".claude", To: "/p/root"}}, home: "/h",
			in:   "a /t/home/.claude/x /t/home/.config /t/home/.claude.json /t/home/.claude-x /t/home/.claude. /t/home",
			want: "a /p/root/x /h/.config /h/.claude.json /h/.claude-x /p/root. /h"},
		{name: "raw and resolved spellings, longest first", goos: "darwin", temps: []string{"/var/t/home", "/private/var/t/home"}, links: []Link{{Rel: ".claude", To: "/p"}}, home: "/h",
			in: "/private/var/t/home/.claude/a /var/t/home/b", want: "/p/a /h/b"},
		{name: "a nested link", goos: "linux", temps: []string{"/t/home"}, links: []Link{{Rel: ".config/opencode", To: "/p"}}, home: "/h",
			in: "/t/home/.config/opencode/a /t/home/.config/other /t/home/.config", want: "/p/a /h/.config/other /h/.config"},
		{name: "a longer name is another path", goos: "linux", temps: []string{"/t/home"}, home: "/h",
			in: "/t/homework /t/home-2", want: "/t/homework /t/home-2"},
		{name: "escaped forms keep their style", goos: "windows", temps: []string{`C:\T\home`}, links: []Link{{Rel: ".claude", To: `D:\p`}}, home: `C:\U\me`,
			in:   `c:\t\HOME\.claude\a "C:\\T\\home\\.claude\\b" C:\\\\T\\\\home\\\\c C:/T/home/.claude/d C:\T\home/.claude/e`,
			want: `D:\p\a "D:\\p\\b" C:\\\\U\\\\me\\\\c D:/p/d D:\p/e`},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, changed := rewrite([]byte(c.in), c.temps, c.links, c.home, c.goos)
			if string(got) != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
			if changed != (c.in != c.want) {
				t.Errorf("changed=%v", changed)
			}
		})
	}
}

func TestRewriteUsesThisSystem(t *testing.T) {
	got, _ := Rewrite([]byte("/t/home/a"), []string{"", "/t/home"}, nil, "/h")
	if string(got) != "/h/a" {
		t.Errorf("got %s", got)
	}
}
