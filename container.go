package cke

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/opencontainers/selinux/go-selinux"

	"github.com/cybozu-go/cke/internal/images"
)

const (
	// CKELabelName is the name of a Docker label used by CKE.
	CKELabelName = "com.cybozu.cke"
)

// ContainerEngine defines interfaces for a container engine.
type ContainerEngine interface {
	// PullImage pulls an image.
	PullImage(img images.Image) error
	// Run runs a container as a foreground process.
	Run(img images.Image, binds []Mount, command string, args ...string) error
	// RunWithInput runs a container as a foreground process with stdin as a string.
	RunWithInput(img images.Image, binds []Mount, command, input string, args ...string) error
	/// RunWithOutput runs a container as a foreground process and get stdout and stderr.
	RunWithOutput(img images.Image, binds []Mount, command string, args ...string) ([]byte, []byte, error)
	// RunSystem runs the named container as a system service.
	RunSystem(name string, img images.Image, opts []string, params, extra ServiceParams) error
	// Exists returns if named system container exists.
	Exists(name string) (bool, error)
	// Stop stops the named system container.
	Stop(name string) error
	// Kill kills the named system container.
	Kill(name string) error
	// Remove removes the named system container.
	Remove(name string) error
	// Inspect returns ServiceStatus for the named container.
	Inspect(name []string) (map[string]ServiceStatus, error)
	// VolumeCreate creates a local volume.
	VolumeCreate(name string) error
	// VolumeRemove creates a local volume.
	VolumeRemove(name string) error
	// VolumeExists returns true if the named volume exists.
	VolumeExists(name string) (bool, error)
}

// CKELabel is the value of the CKELabelName label of a container run by CKE.
type CKELabel struct {
	BuiltInParams ServiceParams `json:"builtin"`
	ExtraParams   ServiceParams `json:"extra"`
	// Image is the digest-pinned reference the container was started with.
	// docker reports only the tag reference given to docker run.
	Image string `json:"image,omitempty"`
}

// Docker is an implementation of ContainerEngine.
func Docker(agent Agent) ContainerEngine {
	return docker{agent}
}

type docker struct {
	agent Agent
}

func (c docker) PullImage(img images.Image) error {
	stdout, stderr, err := c.agent.Run("docker image list --digests --format '{{.Repository}}:{{.Tag}}@{{.Digest}}'")
	if err != nil {
		return fmt.Errorf("%w, stdout: %s, stderr: %s", err, stdout, stderr)
	}

	noDigest := img.TagRef() + "@<none>"
	for line := range strings.SplitSeq(strings.TrimSpace(string(stdout)), "\n") {
		// Accept if FullRef matches (registry pull) or image has no digest (docker load).
		if line == img.FullRef() || line == noDigest {
			return nil
		}
	}

	stdout, stderr, err = c.agent.Run("docker image pull " + img.DigestRef())
	if err != nil {
		return fmt.Errorf("docker image pull %s: %w, stdout: %s, stderr: %s", img.DigestRef(), err, stdout, stderr)
	}
	stdout, stderr, err = c.agent.Run("docker image tag " + img.DigestRef() + " " + img.TagRef())
	if err != nil {
		return fmt.Errorf("docker image tag %s %s: %w, stdout: %s, stderr: %s", img.DigestRef(), img.TagRef(), err, stdout, stderr)
	}
	return nil
}

func (c docker) Run(img images.Image, binds []Mount, command string, args ...string) error {
	if err := c.PullImage(img); err != nil {
		return err
	}

	runArgs := []string{
		"docker",
		"run",
		"--log-driver=journald",
		"--pull=never",
		"--rm",
		"--network=host",
		"--uts=host",
		"--read-only",
	}
	for _, m := range binds {
		o := "rw"
		if m.ReadOnly {
			o = "ro"
		}
		runArgs = append(runArgs, fmt.Sprintf("--volume=%s:%s:%s", m.Source, m.Destination, o))
	}
	runArgs = append(runArgs, img.TagRef(), command)
	runArgs = append(runArgs, args...)

	_, _, err := c.agent.Run(strings.Join(runArgs, " "))
	return err
}

func (c docker) RunWithInput(img images.Image, binds []Mount, command, input string, args ...string) error {
	if err := c.PullImage(img); err != nil {
		return err
	}

	runArgs := []string{
		"docker",
		"run",
		"--log-driver=journald",
		"--pull=never",
		"--rm",
		"-i",
		"--network=host",
		"--uts=host",
		"--read-only",
	}
	for _, m := range binds {
		o := "rw"
		if m.ReadOnly {
			o = "ro"
		}
		runArgs = append(runArgs, fmt.Sprintf("--volume=%s:%s:%s", m.Source, m.Destination, o))
	}
	runArgs = append(runArgs, img.TagRef(), command)
	runArgs = append(runArgs, args...)

	return c.agent.RunWithInput(strings.Join(runArgs, " "), input)
}

func (c docker) RunWithOutput(img images.Image, binds []Mount, command string, args ...string) ([]byte, []byte, error) {
	if err := c.PullImage(img); err != nil {
		return nil, nil, err
	}

	runArgs := []string{
		"docker",
		"run",
		"--log-driver=journald",
		"--pull=never",
		"--rm",
		"--network=host",
		"--uts=host",
		"--read-only",
	}
	for _, m := range binds {
		o := "rw"
		if m.ReadOnly {
			o = "ro"
		}
		runArgs = append(runArgs, fmt.Sprintf("--volume=%s:%s:%s", m.Source, m.Destination, o))
	}
	runArgs = append(runArgs, img.TagRef(), command)
	runArgs = append(runArgs, args...)

	stdout, stderr, err := c.agent.Run(strings.Join(runArgs, " "))

	return stdout, stderr, err
}

func (c docker) RunSystem(name string, img images.Image, opts []string, params, extra ServiceParams) error {
	if err := c.PullImage(img); err != nil {
		return err
	}

	id, err := c.getID(name)
	if err != nil {
		return err
	}
	if len(id) != 0 {
		cmdline := "docker rm " + name
		stdout, stderr, err := c.agent.Run(cmdline)
		if err != nil {
			return fmt.Errorf("%w, cmdline: %s, stdout: %s, stderr: %s", err, cmdline, stdout, stderr)
		}
	}

	args := []string{
		"docker",
		"run",
		"--log-driver=journald",
		"--pull=never",
		"-d",
		"--name=" + name,
		"--read-only",
		"--network=host",
		"--uts=host",
	}
	args = append(args, opts...)

	for _, m := range append(params.ExtraBinds, extra.ExtraBinds...) {
		var opts []string
		if m.ReadOnly {
			opts = append(opts, "ro")
		} else {
			opts = append(opts, "rw")
		}
		if len(m.Propagation) > 0 {
			opts = append(opts, m.Propagation.String())
		}

		// Only if SELinux Label is specified and the mode of SELinux is enforcing,
		// CKE set the SELinux Label to a Docker volume.
		if len(m.Label) > 0 && selinux.EnforceMode() == selinux.Enforcing {
			opts = append(opts, m.Label.String())
		}
		args = append(args, fmt.Sprintf("--volume=%s:%s:%s", m.Source, m.Destination, strings.Join(opts, ",")))
	}
	for k, v := range params.ExtraEnvvar {
		args = append(args, "-e", fmt.Sprintf("%s=%s", k, v))
	}
	for k, v := range extra.ExtraEnvvar {
		args = append(args, "-e", fmt.Sprintf("%s=%s", k, v))
	}

	label := CKELabel{
		BuiltInParams: params,
		ExtraParams:   extra,
		Image:         img.FullRef(),
	}
	data, err := json.Marshal(label)
	if err != nil {
		return err
	}
	labelFile, err := c.putData(CKELabelName + "=" + string(data))
	if err != nil {
		return err
	}
	args = append(args, "--label-file="+labelFile)

	args = append(args, img.TagRef())

	args = append(args, params.ExtraArguments...)
	args = append(args, extra.ExtraArguments...)

	cmdline := strings.Join(args, " ")
	stdout, stderr, err := c.agent.Run(cmdline)
	if err != nil {
		return fmt.Errorf("%w, cmdline: %s, stdout: %s, stderr: %s", err, cmdline, stdout, stderr)
	}
	return nil
}

func (c docker) Stop(name string) error {
	cmdline := "docker container stop " + name
	stdout, stderr, err := c.agent.Run(cmdline)
	if err != nil {
		return fmt.Errorf("%w, cmdline: %s, stdout: %s, stderr: %s", err, cmdline, stdout, stderr)
	}
	return nil
}

func (c docker) Kill(name string) error {
	cmdline := "docker container kill " + name
	stdout, stderr, err := c.agent.Run(cmdline)
	if err != nil {
		return fmt.Errorf("%w, cmdline: %s, stdout: %s, stderr: %s", err, cmdline, stdout, stderr)
	}
	return nil
}

func (c docker) Remove(name string) error {
	cmdline := "docker container rm " + name
	stdout, stderr, err := c.agent.Run(cmdline)
	if err != nil {
		return fmt.Errorf("%w, cmdline: %s, stdout: %s, stderr: %s", err, cmdline, stdout, stderr)
	}
	return nil
}

func (c docker) putData(data string) (string, error) {
	b := make([]byte, 16)
	_, err := rand.Read(b)
	if err != nil {
		return "", err
	}
	fileName := filepath.Join("/tmp", hex.EncodeToString(b))
	err = c.agent.RunWithInput("tee "+fileName, data)
	if err != nil {
		return "", err
	}
	return fileName, nil
}

func (c docker) getID(name string) (string, error) {
	cmdline := "docker ps -a --no-trunc --filter name=^/" + name + "$ --format {{.ID}}"
	stdout, stderr, err := c.agent.Run(cmdline)
	if err != nil {
		return "", fmt.Errorf("%w, cmdline: %s, stdout: %s, stderr: %s", err, cmdline, stdout, stderr)
	}
	return strings.TrimSpace(string(stdout)), nil
}

func (c docker) getIDs(names []string) (map[string]string, error) {
	filters := make([]string, len(names))
	for i, name := range names {
		filters[i] = "--filter name=^/" + name + "$"
	}
	cmdline := "docker ps -a --no-trunc " + strings.Join(filters, " ") + " --format {{.Names}}:{{.ID}}"
	stdout, stderr, err := c.agent.Run(cmdline)
	if err != nil {
		return nil, fmt.Errorf("%w, cmdline: %s, stdout: %s, stderr: %s", err, cmdline, stdout, stderr)
	}

	ids := make(map[string]string)
	scanner := bufio.NewScanner(bytes.NewReader(stdout))
	for scanner.Scan() {
		nameID := strings.Split(scanner.Text(), ":")
		ids[nameID[0]] = nameID[1]
	}
	return ids, nil
}

func (c docker) Exists(name string) (bool, error) {
	id, err := c.getID(name)
	if err != nil {
		return false, err
	}
	return len(id) != 0, nil
}

// this is a partial copy of ContainerJSON in github.com/moby/moby/api/types
type containerJSON struct {
	Name   string
	Config struct {
		Image  string
		Labels map[string]string
	}
	State struct {
		Running bool
	}
}

func (c docker) Inspect(names []string) (map[string]ServiceStatus, error) {
	retryCount := 0
RETRY:
	nameIds, err := c.getIDs(names)
	if err != nil {
		return nil, err
	}

	var ids []string
	for _, id := range nameIds {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, nil
	}

	cmdline := "docker container inspect " + strings.Join(ids, " ")
	stdout, stderr, err := c.agent.Run(cmdline)
	if err != nil {
		retryCount++
		if retryCount >= 3 {
			return nil, fmt.Errorf("%w, cmdline: %s, stdout: %s, stderr: %s", err, cmdline, stdout, stderr)
		}
		goto RETRY
	}

	var djs []containerJSON
	err = json.Unmarshal(stdout, &djs)
	if err != nil {
		return nil, err
	}

	statuses := make(map[string]ServiceStatus)
	for _, dj := range djs {
		name := strings.TrimPrefix(dj.Name, "/")

		var params CKELabel
		label := dj.Config.Labels[CKELabelName]

		err = json.Unmarshal([]byte(label), &params)
		if err != nil {
			return nil, err
		}
		image := params.Image
		if image == "" {
			image = dj.Config.Image
		}
		statuses[name] = ServiceStatus{
			Running:       dj.State.Running,
			Image:         image,
			BuiltInParams: params.BuiltInParams,
			ExtraParams:   params.ExtraParams,
		}
	}

	return statuses, nil
}

func (c docker) VolumeCreate(name string) error {
	cmdline := "docker volume create " + name
	stdout, stderr, err := c.agent.Run(cmdline)
	if err != nil {
		return fmt.Errorf("%w, cmdline: %s, stdout: %s, stderr: %s", err, cmdline, stdout, stderr)
	}
	return nil
}

func (c docker) VolumeRemove(name string) error {
	cmdline := "docker volume remove " + name
	stdout, stderr, err := c.agent.Run(cmdline)
	if err != nil {
		return fmt.Errorf("%w, cmdline: %s, stdout: %s, stderr: %s", err, cmdline, stdout, stderr)
	}
	return nil
}

func (c docker) VolumeExists(name string) (bool, error) {
	cmdline := "docker volume list -q"
	stdout, stderr, err := c.agent.Run(cmdline)
	if err != nil {
		return false, fmt.Errorf("%w, cmdline: %s, stdout: %s, stderr: %s", err, cmdline, stdout, stderr)
	}

	if slices.Contains(strings.Split(string(stdout), "\n"), name) {
		return true, nil
	}
	return false, nil
}
