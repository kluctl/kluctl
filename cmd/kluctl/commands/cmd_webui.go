package commands

import (
	"context"
	"fmt"
	"github.com/kluctl/kluctl/v2/pkg/k8s"
	"github.com/kluctl/kluctl/v2/pkg/results"
	"github.com/kluctl/kluctl/v2/pkg/utils"
	"github.com/kluctl/kluctl/v2/pkg/webui"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type webuiCmd struct {
	Run_  webuiRunCmd   `cmd:"run" help:"Run the Kluctl Webui"`
	Build webuiBuildCmd `cmd:"build" help:"Build the static Kluctl Webui"`
}

func createResultStores(ctx context.Context, kubeconfigOverride string, k8sContexts []string, allContexts, inCluster bool, namespace string) ([]results.ResultStore, []webui.ClusterConnection, error) {
	if namespace != "" {
		if err := k8s.ValidateNamespace(namespace); err != nil {
			return nil, nil, err
		}
	}
	r := clientcmd.NewDefaultClientConfigLoadingRules()
	r.ExplicitPath = kubeconfigOverride

	kcfg, err := r.Load()
	if err != nil {
		return nil, nil, err
	}

	var contexts []string
	if allContexts {
		for name, _ := range kcfg.Contexts {
			contexts = append(contexts, name)
		}
	} else if inCluster {
		// placeholder for current context
		contexts = append(contexts, "")
	} else {
		if len(k8sContexts) == 0 {
			// placeholder for current context
			contexts = append(contexts, "")
		}
		for _, c := range k8sContexts {
			found := false
			for name, _ := range kcfg.Contexts {
				if c == name {
					contexts = append(contexts, name)
					found = true
					break
				}
			}
			if !found {
				return nil, nil, fmt.Errorf("context '%s' not found in kubeconfig", c)
			}
		}
	}

	gh := utils.NewGoHelper(ctx, 4)
	stores := make([]results.ResultStore, len(contexts))
	connections := make([]webui.ClusterConnection, len(contexts))
	for i, c := range contexts {
		i := i
		c := c
		gh.RunE(func() error {
			configOverrides := &clientcmd.ConfigOverrides{
				CurrentContext: c,
			}
			config, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(r, configOverrides).ClientConfig()
			if err != nil {
				return err
			}

			_, mapper, err := k8s.CreateDiscoveryAndMapper(ctx, config)
			if err != nil {
				return err
			}

			kClient, err := client.NewWithWatch(config, client.Options{Mapper: mapper})
			if err != nil {
				return err
			}
			contextName := c
			if contextName == "" {
				contextName = kcfg.CurrentContext
			}
			store, err := results.NewResultStoreSecretsWithOptions(ctx, config, kClient, results.ResultStoreSecretsOptions{
				Namespace: namespace, DeploymentNamespace: namespace, ConnectionKey: "context:" + contextName,
			})
			if err != nil {
				return fmt.Errorf("result store for context %q: %w", contextName, err)
			}
			stores[i] = store
			connections[i] = webui.ClusterConnection{Config: config, Mapper: mapper, Key: store.ClusterKey(), Namespace: namespace}
			return nil
		})
	}
	gh.Wait()
	if gh.ErrorOrNil() != nil {
		return nil, nil, gh.ErrorOrNil()
	}

	return stores, connections, nil
}
