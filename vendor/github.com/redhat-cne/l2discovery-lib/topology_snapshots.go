package l2lib

import (
	"context"
	"fmt"

	"github.com/redhat-cne/l2discovery-lib/pkg/l2client"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func discoverySnapshotReader(ctx context.Context, mode L2DaemonsetMode, ptpInterfacesOnly bool) (func(context.Context) (L2Info, error), error) {
	pods, err := listDiscoveryPods(ctx)
	if err != nil {
		return nil, fmt.Errorf("could not get l2 discovery pods: %w", err)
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
	return func(ctx context.Context) (L2Info, error) {
		reports, err := readTopologyReports(ctx, expected)
		if err != nil {
			return nil, err
		}
		config, err := topologyFromReports(reports, ptpInterfacesOnly)
		if err != nil {
			return nil, err
		}
		config.L2DsMode = mode
		return config, nil
	}, nil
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
