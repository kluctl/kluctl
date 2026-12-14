package kluctl_project

import (
	"context"
	"fmt"

	"github.com/kluctl/kluctl/lib/status"
	"github.com/kluctl/kluctl/v2/pkg/types"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

// ResolveTargetNamespace returns the namespace mode setting, preferring a non-empty override.
func (p *LoadedKluctlProject) ResolveTargetNamespace(targetName, namespaceOverride string) (string, error) {
	if namespaceOverride != "" || targetName == "" {
		return namespaceOverride, nil
	}
	target, err := p.FindTarget(targetName)
	if err != nil {
		return "", err
	}
	return target.Namespace, nil
}

func (p *LoadedKluctlProject) LoadK8sConfig(ctx context.Context, targetName string, contextOverride string, offlineK8s bool) (*rest.Config, string, error) {
	if offlineK8s || p.LoadArgs.SkipK8sConfig {
		return nil, "", nil
	}

	var target *types.Target
	var contextName *string
	if targetName != "" {
		var err error
		target, err = p.FindTarget(targetName)
		if err != nil {
			return nil, "", err
		}
		contextName = target.Context
	}
	if contextOverride != "" {
		contextName = &contextOverride
	}

	if target != nil && target.Kubeconfig != nil && !p.LoadArgs.OverrideTargetKubeconfig {
		cfg, name, err := p.loadTargetKubeconfig(ctx, target, contextName)
		if err != nil {
			return nil, "", fmt.Errorf("loading kubeconfig for target %q: %w", targetName, err)
		}
		if p.LoadArgs.ConfigureTargetRestConfig != nil {
			p.LoadArgs.ConfigureTargetRestConfig(cfg)
		}
		return cfg, name, nil
	}

	clientConfig, rawConfig, err := p.LoadArgs.ClientConfigGetter(contextName)
	if err != nil {
		if contextName == nil && clientcmd.IsEmptyConfig(err) {
			status.Warning(ctx, "No valid KUBECONFIG provided, which means the Kubernetes client is not available. Depending on your deployment project, this might cause follow-up errors.")
			return nil, "", nil
		}
		return nil, "", err
	}
	if rawConfig == nil {
		return clientConfig, "", nil
	}
	return clientConfig, rawConfig.CurrentContext, nil
}
