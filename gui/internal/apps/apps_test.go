package apps

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fakeResolver(files map[string]string) *resolver {
	return &resolver{
		lookPath: func(name string) (string, error) {
			if _, ok := files["/usr/bin/"+name]; ok {
				return "/usr/bin/" + name, nil
			}
			return "", errors.New("not found")
		},
		readFile: func(path string) ([]byte, error) {
			if content, ok := files[path]; ok {
				return []byte(content), nil
			}
			return nil, os.ErrNotExist
		},
		flatpakRoots: []string{"/var/lib/flatpak"},
	}
}

func TestNames(t *testing.T) {
	testResolver := fakeResolver(map[string]string{
		"/var/lib/flatpak/app/com.discordapp.Discord/current/active/metadata":                         "[Application]\nname=com.discordapp.Discord\ncommand=com.discordapp.Discord\n",
		"/var/lib/flatpak/app/com.discordapp.Discord/current/active/files/bin/com.discordapp.Discord": "#!/bin/sh\nexport FOO=1\nexec zypak-wrapper /app/discord/Discord \"$@\"\n",
		"/var/lib/flatpak/app/org.example.Tool/current/active/metadata":                               "[Application]\ncommand=tool-launcher\n",
		"/usr/bin/google-chrome-stable":                                                               "#!/bin/bash\nHERE=\"/opt/google/chrome\"\nexec -a \"$0\" \"$HERE/chrome\" \"$@\"\n",
		"/usr/bin/lutris":                                                                             "#!/usr/bin/python3\nimport lutris\n",
		"/usr/bin/foo":                                                                                "#!/bin/sh\nif [ -n \"$X\" ]; then exec \"$@\"; fi\nexec >/dev/null 2>&1\nexec /usr/bin/python3 /usr/lib/foo/foo.py\n",
	})
	cases := []struct {
		exec, names, via, kind string
	}{
		{`firefox %u`, "firefox", "", ""},
		{`env DESKTOPINTEGRATION=1 /home/u/AppImages/dbx.appimage %U`, "dbx.appimage", "", ""},
		{`/usr/bin/distrobox-enter  -n deb  --   /usr/share/code/code  %F `, "code", "", ""},
		{`/usr/bin/flatpak run --branch=stable --arch=x86_64 --command=com.discordapp.Discord --file-forwarding com.discordapp.Discord @@u %U @@`, "com.discordapp.discord discord", "", ""},
		{`flatpak run org.example.Tool`, "tool-launcher", "", ""},
		{`flatpak run org.example.Missing`, "", "flatpak", ViaLauncher},
		{`google-chrome-stable %U`, "google-chrome-stable chrome", "", ""},
		{`lutris %U`, "lutris", "", ""},
		{`foo`, "foo", "", ""},
		{`steam steam://rungameid/570`, "", "steam", ViaLauncher},
		{`lutris lutris:rungameid/3`, "", "lutris", ViaLauncher},
		{`xdg-open heroic://launch/legendary/abc`, "", "xdg-open", ViaLauncher},
		{`/opt/google/chrome/google-chrome --profile-directory=Default --app-id=abcdef`, "", "google-chrome", ViaLauncher},
		{`python3 /usr/share/foo/foo.py`, "", "python3", ViaInterpreter},
		{`java -jar /opt/x/x.jar`, "", "java", ViaInterpreter},
		{`sh -c "cd /opt/game && exec ./Game.x86_64"`, "game.x86_64", "", ""},
		{`env WINEPREFIX="/home/u/.wine" wine C:\\Games\\Foo.exe`, "foo.exe", "", ""},
		{`wine start /unix "/home/u/Games/Bar Game.exe"`, "bar game.exe", "", ""},
		{`env WINEPREFIX="/home/u/.wine" wine C:\\ProgramData\\Game.lnk`, "", "wine", ViaLauncher},
		{`prime-run nice -n 5 /usr/bin/blender`, "blender", "", ""},
		{`env -u FOO -S "BAR=1 krita" %F`, "krita", "", ""},
		{`snap run spotify`, "spotify", "", ""},
		{`/usr/bin/python3.12 -m foo`, "", "python3.12", ViaInterpreter},
		{`electron25 /usr/lib/x/app.asar`, "", "electron25", ViaInterpreter},
		{`/opt/phpstorm/bin/phpstorm.sh %f`, "phpstorm.sh", "", ""},
		{`luanti`, "luanti", "", ""},
	}
	for _, testCase := range cases {
		names, via, kind := testResolver.resolveNames(splitExec(unescape(testCase.exec)), "")
		if got := strings.Join(names, " "); got != testCase.names || via != testCase.via || kind != testCase.kind {
			t.Errorf("%s:\n got %q via %q (%s)\nwant %q via %q (%s)", testCase.exec, got, via, kind, testCase.names, testCase.via, testCase.kind)
		}
	}
}

func TestSplitExec(t *testing.T) {
	got := splitExec(`"/opt/My App/run" --name="a \"b\"" %f 100%% @@u %U @@`)
	want := []string{"/opt/My App/run", `--name=a "b"`, "100%"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestScan(t *testing.T) {
	home, systemDir := t.TempDir(), t.TempDir()
	t.Setenv("LANG", "pt_BR.UTF-8")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	entry := func(extra string) string {
		return "[Desktop Entry]\nType=Application\n" + extra + "\n[Desktop Action new]\nName=Other\nExec=other\n"
	}
	write(t, home+"/applications/hidden.desktop", entry("Name=Hidden\nExec=hidden\nHidden=true"))
	write(t, systemDir+"/applications/hidden.desktop", entry("Name=Shown below\nExec=hidden"))
	write(t, home+"/applications/files.desktop", entry("Name=Files\nName[pt_BR]=Arquivos\nName[pt]=Ficheiros\nExec=nautilus --new-window %U\nIcon=org.gnome.Nautilus\nKeywords=folder;manager;"))
	write(t, systemDir+"/applications/files.desktop", entry("Name=Old files\nExec=old"))
	write(t, systemDir+"/applications/kde4/kwrite.desktop", entry("Name=KWrite\nExec=kwrite %U\nIcon=/abs/missing.png"))
	write(t, systemDir+"/applications/nodisplay.desktop", entry("Name=Helper\nExec=helper\nNoDisplay=true"))
	write(t, systemDir+"/applications/kdeonly.desktop", entry("Name=KDE thing\nExec=kthing\nOnlyShowIn=KDE;"))
	write(t, systemDir+"/applications/notgnome.desktop", entry("Name=Not GNOME\nExec=ng\nNotShowIn=GNOME;"))
	write(t, systemDir+"/applications/tryexec.desktop", entry("Name=Missing\nExec=missing\nTryExec=/nonexistent/missing"))
	write(t, systemDir+"/applications/game.desktop", entry("Name=Some Game\nExec=steam steam://rungameid/1\nIcon=steam_icon_1"))
	write(t, systemDir+"/applications/org.example.Maps.desktop", entry("Name=Maps\nExec=gapplication launch org.example.Maps\nDBusActivatable=true"))
	write(t, systemDir+"/dbus-1/services/org.example.Maps.service", "[D-BUS Service]\nName=org.example.Maps\nExec=/usr/libexec/example-maps --gapplication-service\n")
	write(t, systemDir+"/applications/link.desktop", "[Desktop Entry]\nType=Link\nName=Site\nURL=https://example.com\n")
	// Icons: a theme inheriting hicolor, and a pixmap.
	write(t, systemDir+"/icons/hicolor/index.theme", "[Icon Theme]\nName=Hicolor\nDirectories=48x48/apps,scalable/apps\n\n[48x48/apps]\nSize=48\nType=Threshold\n\n[scalable/apps]\nSize=128\nMinSize=8\nMaxSize=512\nType=Scalable\n")
	write(t, systemDir+"/icons/hicolor/48x48/apps/org.gnome.Nautilus.png", "png")
	write(t, systemDir+"/icons/hicolor/scalable/apps/org.gnome.Nautilus.svg", "<svg/>")
	write(t, systemDir+"/icons/Mine/index.theme", "[Icon Theme]\nName=Mine\nInherits=hicolor\nDirectories=64x64/apps\n\n[64x64/apps]\nSize=64\nType=Fixed\n")
	write(t, systemDir+"/icons/Mine/64x64/apps/steam_icon_1.png", "png")
	write(t, systemDir+"/pixmaps/kwrite.xpm", "xpm")

	scanOptions := Options{Lang: "pt", Desktops: []string{"GNOME"}, DataDirs: []string{home, systemDir}}
	scanOptions.Icons = NewIconTheme("Mine", 128, scanOptions.DataDirs)
	entriesByID := map[string]Entry{}
	var order []string
	for _, scanned := range Scan(scanOptions) {
		entriesByID[scanned.ID] = scanned
		order = append(order, scanned.Name)
	}
	if want := []string{"Arquivos", "KWrite", "Maps", "Some Game"}; !reflect.DeepEqual(order, want) {
		t.Fatalf("entries %q, want %q", order, want)
	}
	filesEntry := entriesByID["files.desktop"]
	if !reflect.DeepEqual(filesEntry.Match, []string{"nautilus"}) || filesEntry.IconPath != systemDir+"/icons/hicolor/scalable/apps/org.gnome.Nautilus.svg" ||
		!reflect.DeepEqual(filesEntry.Keywords, []string{"folder", "manager"}) {
		t.Errorf("files: %+v", filesEntry)
	}
	if kwriteEntry := entriesByID["kde4-kwrite.desktop"]; kwriteEntry.IconPath != "" || !reflect.DeepEqual(kwriteEntry.Match, []string{"kwrite"}) {
		t.Errorf("kwrite: %+v", kwriteEntry)
	}
	if mapsEntry := entriesByID["org.example.Maps.desktop"]; !reflect.DeepEqual(mapsEntry.Match, []string{"example-maps"}) || mapsEntry.Via != "" {
		t.Errorf("maps: %+v", mapsEntry)
	}
	if gameEntry := entriesByID["game.desktop"]; len(gameEntry.Match) != 0 || gameEntry.Via != "steam" || gameEntry.IconPath != systemDir+"/icons/Mine/64x64/apps/steam_icon_1.png" {
		t.Errorf("game: %+v", gameEntry)
	}
}

func TestProcesses(t *testing.T) {
	root := t.TempDir()
	proc := func(pid, uid, comm string, argv ...string) {
		write(t, root+"/"+pid+"/status", "Name:\t"+comm+"\nUid:\t"+uid+"\t"+uid+"\t"+uid+"\t"+uid+"\n")
		write(t, root+"/"+pid+"/comm", comm+"\n")
		cmdline := ""
		for _, arg := range argv {
			cmdline += arg + "\x00"
		}
		write(t, root+"/"+pid+"/cmdline", cmdline)
	}
	proc("100", "1000", "firefox", "/usr/lib/firefox/firefox")
	proc("101", "1000", "firefox", "/usr/lib/firefox/firefox", "-contentproc")
	proc("102", "1000", "Game.exe", `Z:\home\u\Games\Game.exe`)
	proc("103", "1000", "wineserver", "wineserver")
	proc("104", "1000", "services.exe", `C:\windows\system32\services.exe`)
	proc("105", "1000", "kworker/0:1")
	proc("106", "0", "sshd", "/usr/sbin/sshd")
	proc("107", "1000", "gnome-shell-cal", "/usr/libexec/gnome-shell-calendar-server")
	proc("108", "1000", "Discord", "/app/discord/Discord")
	proc("110", "1000", "(sd-pam)", "(sd-pam)")
	proc("109", "1000", "wine64-preloade", "/usr/bin/wine64-preloader", `C:\Games\Long Game Name.exe`)
	entries := []Entry{
		{Name: "Firefox", Match: []string{"firefox"}, Icon: "/appicon/1"},
		{Name: "Discord", Match: []string{"com.discordapp.discord"}, WMClass: "discord"},
	}
	var got []string
	for _, process := range Processes(root, 1000, entries) {
		got = append(got, process.Kind+":"+process.Name+"="+process.Match+"×"+string(rune('0'+process.Count)))
	}
	want := []string{
		"app:Discord=discord×1", "app:Firefox=firefox×2",
		"windows:Game.exe=game.exe×1", "windows:Long Game Name.exe=long game name.exe×1",
		"other:gnome-shell-calendar-server=gnome-shell-calendar-server×1",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got\n %q\nwant\n %q", got, want)
	}
}
