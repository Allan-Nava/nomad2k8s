// Package nomad reads a Nomad job in its JSON form, the one the Nomad API uses: what
// `nomad job run -output job.nomad.hcl` prints (the job wrapped in {"Job": …}) and what
// `nomad job inspect <id>` prints. Reading JSON keeps the tool free of dependencies; HCL is
// turned into JSON by Nomad itself, which is also the parser that knows its own syntax.
//
// Only the fields the conversion reads are modelled. Durations are nanoseconds, as in the API.
package nomad

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// Job is a Nomad job.
type Job struct {
	ID          string
	Name        string
	Namespace   string
	Type        string // service, batch, system, sysbatch
	Datacenters []string
	Constraints []Constraint
	Affinities  []json.RawMessage
	Spreads     []Spread
	Update      *Update
	Periodic    *Periodic
	Meta        map[string]string
	TaskGroups  []TaskGroup
}

// TaskGroup is the unit Nomad places together: a pod.
type TaskGroup struct {
	Name          string
	Count         *int
	Constraints   []Constraint
	Spreads       []Spread
	Networks      []Network
	Services      []Service
	Tasks         []Task
	Update        *Update
	Volumes       map[string]Volume
	RestartPolicy json.RawMessage
	Scaling       *Scaling
}

// Task is a container, when its driver is docker or podman.
type Task struct {
	Name         string
	Driver       string
	Config       map[string]any
	Env          map[string]string
	Resources    *Resources
	Services     []Service
	Templates    []Template
	Lifecycle    *Lifecycle
	Vault        json.RawMessage
	VolumeMounts []VolumeMount
	Artifacts    []json.RawMessage
	Constraints  []Constraint
	User         string
	KillTimeout  int64
}

// Resources are MHz of CPU and MB of memory.
type Resources struct {
	CPU         int
	Cores       int
	MemoryMB    int
	MemoryMaxMB int
}

// Network is a group's network: its mode and its ports.
type Network struct {
	Mode          string
	DynamicPorts  []Port
	ReservedPorts []Port
}

// Port is a named port. Value is the host port (0 when dynamic), To the port inside the task.
type Port struct {
	Label string
	Value int
	To    int
}

// Service is a Consul (or Nomad) service registration.
type Service struct {
	Name      string
	PortLabel string
	Tags      []string
	Checks    []Check
	Connect   json.RawMessage
	Provider  string
}

// Check is a service health check.
type Check struct {
	Name         string
	Type         string // http, tcp, grpc, script
	Path         string
	Protocol     string
	PortLabel    string
	Interval     int64
	Timeout      int64
	Command      string
	Args         []string
	CheckRestart *CheckRestart
}

// CheckRestart makes a failing check restart the task: that is a liveness probe.
type CheckRestart struct {
	Limit int
	Grace int64
}

// Template is a consul-template rendered into the task's directory.
type Template struct {
	EmbeddedTmpl string
	SourcePath   string
	DestPath     string
	ChangeMode   string
	Envvars      bool
}

// Lifecycle is when a task runs relative to the main tasks.
type Lifecycle struct {
	Hook    string // prestart, poststart, poststop
	Sidecar bool
}

// Update is the deployment strategy.
type Update struct {
	MaxParallel     *int
	Canary          int
	MinHealthyTime  int64
	HealthyDeadline int64
	AutoRevert      bool
	AutoPromote     bool
	HealthCheck     string
}

// Periodic makes a batch job a cron job.
type Periodic struct {
	Enabled         *bool
	Spec            string
	SpecType        string
	ProhibitOverlap bool
	TimeZone        string
}

// Volume is a group volume: host or csi. A per_alloc CSI volume gives each allocation its own
// volume (source[0], source[1]…).
type Volume struct {
	Type           string
	Source         string
	ReadOnly       bool
	AccessMode     string // single-node-writer, multi-node-multi-writer…
	AttachmentMode string // file-system, block-device
	PerAlloc       bool
}

// VolumeMount mounts a group volume into a task.
type VolumeMount struct {
	Volume      string
	Destination string
	ReadOnly    bool
}

// Scaling is a group's scaling block, read by the Nomad Autoscaler. Policy is free-form: the
// autoscaler's plugins define it, and HCL blocks decode to nested maps or to lists of them.
type Scaling struct {
	Enabled *bool
	Min     int
	Max     int
	Policy  map[string]any
}

// Spread asks the scheduler to spread allocations over the values of a node attribute.
type Spread struct {
	Attribute    string
	Weight       int
	SpreadTarget []SpreadTarget
}

// SpreadTarget is the share of allocations a spread wants on one value.
type SpreadTarget struct {
	Value   string
	Percent int
}

// Constraint is a placement rule.
type Constraint struct {
	LTarget string
	RTarget string
	Operand string
}

func (c Constraint) String() string {
	return fmt.Sprintf("%s %s %s", c.LTarget, c.Operand, c.RTarget)
}

// Seconds turns an API duration (nanoseconds) into whole seconds, rounding up so a probe never
// gets a shorter time than Nomad gave.
func Seconds(ns int64) int {
	if ns <= 0 {
		return 0
	}
	d := time.Duration(ns)
	s := int(d / time.Second)
	if d%time.Second != 0 {
		s++
	}
	return s
}

// Parse reads a job, bare or wrapped in {"Job": …}.
func Parse(r io.Reader) (*Job, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return nil, errors.New("not a JSON job: convert HCL first with `nomad job run -output job.nomad.hcl > job.json`")
	}
	var wrapped struct{ Job *Job }
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		return nil, fmt.Errorf("reading the job: %w", err)
	}
	job := wrapped.Job
	if job == nil {
		job = &Job{}
		if err := json.Unmarshal(raw, job); err != nil {
			return nil, fmt.Errorf("reading the job: %w", err)
		}
	}
	if job.ID == "" && job.Name == "" {
		return nil, errors.New("the JSON has no job ID or Name: is it a Nomad job?")
	}
	if job.Name == "" {
		job.Name = job.ID
	}
	if job.Type == "" {
		job.Type = "service"
	}
	if len(job.TaskGroups) == 0 {
		return nil, errors.New("the job has no task group")
	}
	return job, nil
}
