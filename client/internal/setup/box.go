package setup

import (
	"encoding/json"
	"strconv"
	"strings"
)

// preflight reads the box and changes nothing: one key=value line a
// fact, listen= once for each socket on 80 or 443. ss -p and
// applied.json need root, which uid= shows the session has.
const preflight = `echo "uid=$(id -u)"
[ -r /etc/os-release ] && . /etc/os-release && echo "os=$ID $VERSION_ID"
echo "systemd=$(systemctl --version | sed -n '1s/^systemd \([0-9]*\).*/\1/p')"
echo "arch=$(dpkg --print-architecture)"
echo "virt=$(systemd-detect-virt --container)"
echo "curl=$(command -v curl)"
echo "moteld=$(dpkg-query -W -f='${db:Status-Abbrev}${Version}' moteld 2>/dev/null)"
echo "active=$(systemctl is-active moteld)"
echo "addresses=$(hostname -I)"
ss -Hltnp '( sport = :80 or sport = :443 )' | sed 's/^/listen=/'
echo "applied=$(cat /var/lib/motel-box/applied.json 2>/dev/null | tr -d '\n')"
echo "libatomic=$(dpkg-query -W -f='${db:Status-Abbrev}' libatomic1 2>/dev/null)"
`

// install is docs/first-deploy.md's install block, which the page
// holds byte for byte (TestPageHoldsTheCommands): v, the release, comes
// from the ssh command line, as the page's block before it sets it.
// apt gets -y, as no person answers it over ssh's sh -s.
const install = `arch=$(dpkg --print-architecture)   # amd64 or arm64
deb=moteld_$(echo "$v" | tr - .)_${arch}.deb
base=https://github.com/smallhoursorg/motel/releases/download/v$v
mkdir -p /var/local/motel && cd /var/local/motel &&
  curl -fsSLO "$base/$deb" && curl -fsSLO "$base/checksums.txt" &&
  sha256sum -c --ignore-missing checksums.txt &&
  apt-get update && apt install -y "./$deb" &&
  systemctl enable --now moteld
`

// applied is /var/lib/motel-box/applied.json as setup reads it: the
// commit the box runs, its file, and who signed it, "init" until the
// first push (box/DESIGN-box.md, "`moteld init`").
type applied struct {
	SHA    string `json:"sha"`
	Path   string `json:"path"`
	Signer string `json:"signer"`
}

// facts are what the preflight printed.
type facts struct {
	uid, os, arch, virt, curl string
	systemd                   int
	// status is dpkg's two letters, "ii" when installed and configured;
	// version is the package's, with dpkg's ~ where the release has -.
	status, version string
	active          bool
	addresses       []string
	// others are the sockets on 80 or 443 that are not moteld's.
	others  []string
	applied *applied
	// appliedBad is applied.json present but not read as one.
	appliedBad bool
	// libatomic is libatomic1 installed, which the Node example's
	// executable needs on arm64.
	libatomic bool
}

func readFacts(out string) facts {
	var f facts
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch k {
		case "uid":
			f.uid = v
		case "os":
			f.os = v
		case "systemd":
			f.systemd, _ = strconv.Atoi(v)
		case "arch":
			f.arch = v
		case "virt":
			f.virt = v
		case "curl":
			f.curl = v
		case "moteld":
			if len(v) >= 3 {
				f.status, f.version = strings.TrimSpace(v[:3]), strings.TrimSpace(v[3:])
			}
		case "active":
			f.active = v == "active"
		case "libatomic":
			f.libatomic = strings.HasPrefix(v, "ii")
		case "addresses":
			f.addresses = strings.Fields(v)
		case "listen":
			if !strings.Contains(v, `(("moteld",`) {
				f.others = append(f.others, strings.Join(strings.Fields(v), " "))
			}
		case "applied":
			if v == "" {
				continue
			}
			var a applied
			if err := json.Unmarshal([]byte(v), &a); err != nil || a.SHA == "" {
				f.appliedBad = true
				continue
			}
			f.applied = &a
		}
	}
	return f
}

// installed says whether moteld is installed and configured, at
// whatever version: dpkg's second letter, whatever was asked of it
// (ii, or hi held).
func (f facts) installed() bool { return len(f.status) == 2 && f.status[1] == 'i' }

// runs says whether the box runs moteld release rel, installed,
// configured and started: what the install step leaves.
func (f facts) runs(rel string) bool {
	return f.installed() && f.active && strings.ReplaceAll(f.version, "~", "-") == rel
}

// pushed says whether the box has taken a push since init: its config
// moves by signed commits now, not by setup.
func (f facts) pushed() bool { return f.applied != nil && f.applied.Signer != "init" }
