package procfs

import (
	"path"
	"regexp"
	"strings"
)

// OwnerKind says what manages a process, judged from its cgroup.
type OwnerKind string

const (
	OwnerNone        OwnerKind = ""
	OwnerService     OwnerKind = "service"      // system systemd unit
	OwnerUserService OwnerKind = "user-service" // systemd --user unit
	OwnerContainer   OwnerKind = "container"
	OwnerApp         OwnerKind = "app" // desktop app scope (app-*.scope)
)

// Owner describes the manager of a process.
type Owner struct {
	Kind OwnerKind
	// Name is the unit name for services, the desktop id for apps, and the
	// container ID (64 hex chars) for containers.
	Name string
	// Runtime is "docker" or "podman" for containers.
	Runtime string
}

var (
	containerRe = regexp.MustCompile(`(?:^|/)(docker|libpod)-([0-9a-f]{64})\.scope$`)
	dockerV1Re  = regexp.MustCompile(`/docker/([0-9a-f]{64})$`)
	appScopeRe  = regexp.MustCompile(`^app-(.+?)(?:@[^/]*|-[0-9a-f]+)?\.(scope|service)$`)
)

// ParseOwner classifies a cgroup path.
func ParseOwner(cg string) Owner {
	cg = strings.TrimSuffix(cg, "/container") // podman nests the payload one level deeper
	for _, part := range strings.Split(cg, "/") {
		if m := containerRe.FindStringSubmatch(part); m != nil {
			rt := "docker"
			if m[1] == "libpod" {
				rt = "podman"
			}
			return Owner{Kind: OwnerContainer, Name: m[2], Runtime: rt}
		}
	}
	if m := dockerV1Re.FindStringSubmatch(cg); m != nil {
		return Owner{Kind: OwnerContainer, Name: m[1], Runtime: "docker"}
	}
	leaf := path.Base(cg)
	switch {
	case strings.HasPrefix(cg, "/system.slice/") && strings.HasSuffix(leaf, ".service"):
		return Owner{Kind: OwnerService, Name: leaf}
	case strings.Contains(cg, "/user@") && strings.HasPrefix(leaf, "app-"):
		if m := appScopeRe.FindStringSubmatch(leaf); m != nil {
			return Owner{Kind: OwnerApp, Name: m[1]}
		}
	case strings.Contains(cg, "/user@") && strings.HasSuffix(leaf, ".service") && !strings.HasPrefix(leaf, "user@"):
		return Owner{Kind: OwnerUserService, Name: leaf}
	}
	return Owner{}
}

// ShortID trims a container ID the way docker ps prints it.
func ShortID(id string) string {
	if len(id) > 12 {
		return id[:12]
	}
	return id
}
