package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/cli-runtime/pkg/genericclioptions"
	"k8s.io/cli-runtime/pkg/genericiooptions"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/kumarprabhashanand/pod-broadcast/api/v1alpha1"
)

// createBroadcast runs the plugin with --wait=false and returns the Broadcast it created.
func createBroadcast(t *testing.T, args ...string) v1alpha1.Broadcast {
	t.Helper()
	var cl *cluster
	newCluster := func(f *genericclioptions.ConfigFlags) (*cluster, error) {
		c, err := fakeCluster(&recorder{})(f)
		cl = c
		return c, err
	}
	streams, _, out, errOut := genericiooptions.NewTestIOStreams()
	if code := run(append(args, "--wait=false"), streams, newCluster); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
	var b v1alpha1.Broadcast
	key := client.ObjectKey{Namespace: "shop", Name: strings.TrimSpace(out.String())}
	if err := cl.client.Get(context.Background(), key, &b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestControllerModeCreatesABroadcast(t *testing.T) {
	b := createBroadcast(t, "svc/orders", "spring", "evict-caches", "--mode", "controller",
		"-H", "X-Trace: t1", "--headers-from-secret", "auth", "--concurrency", "5", "--success-codes", "2xx, 404")
	s := b.Spec
	if !strings.HasPrefix(b.Name, "orders-") || s.Target.Service != "orders" || s.Mode != v1alpha1.Once {
		t.Errorf("object = %+v", b)
	}
	r := s.Request
	if r.Method != http.MethodDelete || r.Path != "/actuator/caches" || r.Port != nil || r.DefaultPort != "management" ||
		r.Headers["X-Trace"] != "t1" || len(r.HeadersFromSecrets) != 1 || r.HeadersFromSecrets[0] != "auth" {
		t.Errorf("request = %+v", r)
	}
	if e := s.Execution; e.Concurrency != 5 || *e.Retries != 2 || e.Timeout.Duration.String() != "5s" || strings.Join(e.SuccessCodes, ",") != "2xx,404" {
		t.Errorf("execution = %+v", e)
	}
}

func TestControllerModeRefusesDirectOnlyFlags(t *testing.T) {
	for _, flag := range [][]string{{"--dry-run"}, {"--header-from-env", "X-T=HOME"}} {
		r := runWith(t, nil, threePods(), append([]string{"svc/orders", "--port", "8081", "-X", "GET", "/", "--mode", "controller"}, flag...)...)
		if r.code != 2 || !strings.Contains(r.stderr, "direct mode only") {
			t.Errorf("%v: exit %d, stderr %q", flag, r.code, r.stderr)
		}
	}
}

func finished(name string, phase v1alpha1.Phase, summary v1alpha1.Summary, message string) *v1alpha1.Broadcast {
	return &v1alpha1.Broadcast{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "shop"},
		Spec: v1alpha1.BroadcastSpec{
			Target:  v1alpha1.Target{Service: "orders"},
			Request: v1alpha1.Request{Port: new(intstr.FromInt32(8081)), Method: "DELETE", Path: "/actuator/caches"},
		},
		Status: v1alpha1.BroadcastStatus{
			Phase: phase, Message: message, Summary: summary,
			Pods: []v1alpha1.PodResult{
				{Name: "orders-a", UID: "a", State: v1alpha1.PodSucceeded, Code: 204, Attempts: 1},
				{Name: "orders-b", UID: "b", State: v1alpha1.PodFailed, Code: 500, Attempts: 3, Error: "HTTP 500"},
			},
		},
	}
}

// wait reports each way a broadcast can end, with the exit code its results or its message call for.
func TestWaitReportsEachEnd(t *testing.T) {
	const refused = "no BroadcastPolicy rule allows DELETE /actuator/caches on service/orders"
	tests := []struct {
		name    string
		phase   v1alpha1.Phase
		states  []string
		message string
		code    int
		stdout  string
		stderr  string
	}{
		{"succeeded", v1alpha1.Succeeded, []string{"Succeeded"}, "", 0, "1 targeted: 1 succeeded", ""},
		{"partly failed", v1alpha1.PartiallyFailed, []string{"Succeeded", "Failed"}, "", 1, "orders-b  Failed", ""},
		{"every pod failed", v1alpha1.Failed, []string{"Failed"}, "", 3, "orders-a  Failed", ""},
		{"no pods", v1alpha1.Failed, nil, `no ready pods matched service/orders in namespace "shop"`, 2, "", "broadcast x failed: no ready pods matched"},
		{"rejected", v1alpha1.Rejected, nil, refused, 2, "", "broadcast x rejected: no BroadcastPolicy rule allows"},
		{"cut short", v1alpha1.Failed, []string{"Succeeded"}, refused, 2, "orders-a  Succeeded  204", "broadcast x failed: no BroadcastPolicy rule allows"},
		{"cut short by an older controller", v1alpha1.Rejected, []string{"Succeeded"}, refused, 2, "orders-a  Succeeded  204", "broadcast x rejected: no BroadcastPolicy rule allows"},
		{"expired", v1alpha1.Completed, []string{"Reverted"}, "", 0, "1 succeeded, 1 reverted", ""},
		{"reverted when no longer allowed", v1alpha1.Completed, []string{"Reverted"}, "no longer allowed: " + refused, 0, "1 succeeded, 1 reverted", "broadcast x completed: no longer allowed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := finished("x", tt.phase, v1alpha1.Summary{}, tt.message)
			b.Status.Pods = b.Status.Pods[:len(tt.states)]
			for i, state := range tt.states {
				b.Status.Pods[i].State = state
				b.Status.Summary.Targeted++
				switch state {
				case v1alpha1.PodFailed:
					b.Status.Summary.Failed++
				case v1alpha1.PodReverted:
					b.Status.Summary.Reverted++
					fallthrough
				default:
					b.Status.Summary.Succeeded++
				}
			}
			r := runWith(t, nil, []runtime.Object{b}, "wait", "x")
			if r.code != tt.code || !strings.Contains(r.stdout, tt.stdout) || (tt.stdout == "") != (r.stdout == "") ||
				!strings.Contains(r.stderr, tt.stderr) || (tt.stderr == "") != !strings.Contains(r.stderr, "broadcast x") {
				t.Errorf("exit %d, want %d\nstdout:\n%sstderr:\n%s", r.code, tt.code, r.stdout, r.stderr)
			}
		})
	}
}

func TestWaitAndStopOutputFormats(t *testing.T) {
	cut := finished("cut", v1alpha1.Failed, v1alpha1.Summary{Targeted: 1, Succeeded: 1}, "no BroadcastPolicy rule allows DELETE /actuator/caches on service/orders")
	cut.Status.Pods = cut.Status.Pods[:1]
	r := runWith(t, nil, []runtime.Object{cut}, "wait", "cut", "-o", "json")
	var report struct {
		Outcome string
		Pods    []struct{ Name string }
	}
	if err := json.Unmarshal([]byte(r.stdout), &report); err != nil || r.code != 2 || len(report.Pods) != 1 || !strings.Contains(r.stderr, "broadcast cut failed") {
		t.Errorf("wait -o json: exit %d, %v\nstdout:\n%sstderr:\n%s", r.code, err, r.stdout, r.stderr)
	}

	stopped := finished("debug", v1alpha1.Completed, v1alpha1.Summary{Targeted: 1, Succeeded: 1, Reverted: 1}, "stopped early")
	stopped.Spec.Mode = v1alpha1.Continuous
	stopped.Status.Pods = stopped.Status.Pods[:1]
	stopped.Status.Pods[0].State = v1alpha1.PodReverted
	r = runWith(t, nil, []runtime.Object{stopped}, "stop", "debug", "-o", "yaml")
	if r.code != 0 || !strings.Contains(r.stdout, "state: Reverted") {
		t.Errorf("stop -o yaml: exit %d\nstdout:\n%sstderr:\n%s", r.code, r.stdout, r.stderr)
	}
}

func TestActiveBroadcastEndsWithTheStopHint(t *testing.T) {
	b := finished("debug", v1alpha1.Active, v1alpha1.Summary{Targeted: 2, Succeeded: 1, Failed: 1}, "")
	b.Spec.Mode = v1alpha1.Continuous
	b.Status.ExpiresAt = new(metav1.Now())
	r := runWith(t, nil, []runtime.Object{b}, "wait", "debug")
	if r.code != 1 || !strings.HasSuffix(strings.TrimSpace(r.stderr), "kubectl broadcast stop debug -n shop") {
		t.Errorf("exit %d, stderr %q", r.code, r.stderr)
	}
}

func TestForMakesAContinuousBroadcast(t *testing.T) {
	s := createBroadcast(t, "deploy/orders", "spring", "set-log-level", "com.shop", "DEBUG", "--for", "30m", "-H", "X-Tenant: eu").Spec
	if s.Mode != v1alpha1.Continuous || s.Duration.Duration.String() != "30m0s" || s.Target.WorkloadRef.Kind != "Deployment" {
		t.Errorf("spec = %+v", s)
	}
	if rv := s.Revert; rv == nil || rv.Method != http.MethodPost || rv.Path != "/actuator/loggers/com.shop" || rv.Body != "{}" ||
		rv.Headers["X-Tenant"] != "eu" || rv.Headers["Content-Type"] != "application/json" {
		t.Errorf("revert = %+v", s.Revert)
	}
	// -H replaces a preset's header in the revert as in the request.
	s = createBroadcast(t, "deploy/orders", "spring", "set-log-level", "com.shop", "DEBUG", "--for", "30m", "-H", "Content-Type: text/plain").Spec
	if s.Request.Headers["Content-Type"] != "text/plain" || s.Revert.Headers["Content-Type"] != "text/plain" {
		t.Errorf("request headers %v, revert headers %v", s.Request.Headers, s.Revert.Headers)
	}
	s = createBroadcast(t, "deploy/orders", "spring", "set-log-level", "ROOT", "DEBUG", "--for", "30m", "--revert-to", "warn").Spec
	if s.Revert == nil || s.Revert.Body != `{"configuredLevel":"WARN"}` {
		t.Errorf("revert = %+v, want the level WARN", s.Revert)
	}
	// A raw request has no revert.
	s = createBroadcast(t, "deploy/orders", "--port", "8081", "-X", "POST", "/apply", "--for", "10m", "-H", "X-Tenant: eu").Spec
	if s.Mode != v1alpha1.Continuous || s.Revert != nil || s.Request.Headers["X-Tenant"] != "eu" {
		t.Errorf("spec = %+v", s)
	}
}

func TestStop(t *testing.T) {
	stopped := finished("debug", v1alpha1.Completed, v1alpha1.Summary{Targeted: 1, Succeeded: 1, Reverted: 1}, "stopped early")
	stopped.Spec.Mode = v1alpha1.Continuous
	stopped.Status.Pods = stopped.Status.Pods[:1]
	stopped.Status.Pods[0].State = v1alpha1.PodReverted
	once := finished("once", v1alpha1.Succeeded, v1alpha1.Summary{Targeted: 2, Succeeded: 2}, "")
	once.Spec.Mode = v1alpha1.Once

	r := runWith(t, nil, []runtime.Object{stopped, once}, "stop", "debug")
	if r.code != 0 || !strings.Contains(r.stdout, "orders-a  Reverted") || !strings.Contains(r.stdout, "1 succeeded, 1 reverted") ||
		!strings.Contains(r.stderr, "broadcast debug completed: stopped early") {
		t.Errorf("stop debug: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	r = runWith(t, nil, []runtime.Object{stopped, once}, "stop", "once")
	if r.code != 2 || !strings.Contains(r.stderr, "only Continuous broadcasts can be stopped") {
		t.Errorf("stop once: exit %d, stderr %q", r.code, r.stderr)
	}
	r = runWith(t, nil, nil, "stop", "nope")
	if r.code != 2 || !strings.Contains(r.stderr, `broadcast "nope" not found in namespace "shop"`) {
		t.Errorf("stop nope: exit %d, stderr %q", r.code, r.stderr)
	}
}
