package l2lib

import (
	"context"
	"fmt"
	"maps"
	"os"
	"time"

	"github.com/redhat-cne/l2discovery-lib/pkg/l2client"
	daemonsets "github.com/redhat-cne/privileged-daemonset"
	"github.com/sirupsen/logrus"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// DiscoverL2ConnectivityUntil keeps discovery running while accept
// evaluates topology snapshots. Each snapshot belongs to the caller.
func DiscoverL2ConnectivityUntil(ctx context.Context, ptpInterfacesOnly, allIFs, useContainerCmds bool, image string, accept func(L2Info) bool) (L2Info, error) {
	mode := StringToL2Mode(os.Getenv("L2_DAEMONSET"))
	var pods *corev1.PodList
	var err error
	if mode == Managed {
		defer func() {
			if err := daemonsets.DeleteNamespaceIfPresent(L2DiscoveryNsName); err != nil {
				logrus.Warnf("Could not delete the discovery namespace: %v", err)
			}
		}()
		pods, err = createDiscoveryDaemonSet(allIFs, useContainerCmds, image)
	} else {
		pods, err = listDiscoveryPods(ctx)
	}
	if err != nil {
		return nil, err
	}
	expected := make(map[string]bool, len(pods.Items))
	for _, pod := range pods.Items {
		if pod.Spec.NodeName != "" && pod.DeletionTimestamp == nil {
			expected[pod.Spec.NodeName] = true
		}
	}
	if len(expected) == 0 {
		return nil, fmt.Errorf("no discovery pods scheduled")
	}

	ctx, cancel := context.WithTimeout(ctx, L2DiscoveryDuration*L2DiscoveryRetries)
	snapshots := make(chan map[string]string, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		collectTopologyReports(ctx, expected, snapshots)
	}()
	defer func() {
		cancel()
		<-done
	}()

	for {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("requested topology did not appear in discovery reports: %w", ctx.Err())
		case reports := <-snapshots:
			config, err := topologyFromReports(reports, ptpInterfacesOnly)
			if err != nil {
				logrus.Warnf("Could not build topology from discovery reports: %v", err)
				continue
			}
			config.L2DsMode = mode
			if accept(config) {
				return config, nil
			}
		}
	}
}

func topologyFromReports(reports map[string]string, ptpInterfacesOnly bool) (*L2DiscoveryConfig, error) {
	config := &L2DiscoveryConfig{}
	config.reset()
	config.InitSkippedInterfaces()
	if err := config.decodeReports(reports, ptpInterfacesOnly); err != nil {
		return nil, err
	}
	if err := config.createL2InternalGraph(ptpInterfacesOnly); err != nil {
		return nil, err
	}
	return config, nil
}

func collectTopologyReports(ctx context.Context, expected map[string]bool, snapshots chan map[string]string) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	var last map[string]string
	for ctx.Err() == nil {
		reports, err := readTopologyReports(ctx, expected)
		if err != nil {
			logrus.Debugf("Could not refresh discovery reports: %v", err)
		} else if !maps.Equal(last, reports) {
			last = reports
			// A solver that is already running can skip directly to the newest snapshot.
			select {
			case <-snapshots:
			default:
			}
			snapshots <- reports
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func readTopologyReports(ctx context.Context, expected map[string]bool) (map[string]string, error) {
	pods := l2client.Client.K8sClient.CoreV1().Pods(L2DiscoveryNsName)
	list, err := listDiscoveryPods(ctx)
	if err != nil {
		return nil, err
	}

	reports := make(map[string]string, len(expected))
	for _, pod := range list.Items {
		node := pod.Spec.NodeName
		if !expected[node] || pod.DeletionTimestamp != nil {
			continue
		}
		if _, exists := reports[node]; exists {
			return nil, fmt.Errorf("multiple discovery pods on node %s", node)
		}
		logs, err := pods.GetLogs(pod.Name, &corev1.PodLogOptions{Container: L2DiscoveryContainerName}).DoRaw(ctx)
		if err != nil {
			return nil, fmt.Errorf("reading discovery pod %s: %w", pod.Name, err)
		}
		report, err := latestReport(string(logs))
		if err != nil {
			return nil, fmt.Errorf("reading discovery pod %s: %w", pod.Name, err)
		}
		reports[node] = report
	}
	if len(reports) != len(expected) {
		return nil, fmt.Errorf("received discovery reports from %d of %d nodes", len(reports), len(expected))
	}
	return reports, nil
}

func listDiscoveryPods(ctx context.Context) (*corev1.PodList, error) {
	return l2client.Client.K8sClient.CoreV1().Pods(L2DiscoveryNsName).List(ctx,
		metav1.ListOptions{LabelSelector: "name=" + L2DiscoveryDsName})
}
