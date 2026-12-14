package commands

import (
	"context"
	"fmt"
	"os"

	"github.com/google/uuid"
	"github.com/kluctl/kluctl/lib/git"
	"github.com/kluctl/kluctl/lib/git/auth"
	"github.com/kluctl/kluctl/lib/git/messages"
	ssh_pool "github.com/kluctl/kluctl/lib/git/ssh-pool"
	"github.com/kluctl/kluctl/lib/status"
	"github.com/kluctl/kluctl/v2/cmd/kluctl/args"
	"github.com/kluctl/kluctl/v2/pkg/deployment"
	helm_auth "github.com/kluctl/kluctl/v2/pkg/helm/auth"
	"github.com/kluctl/kluctl/v2/pkg/k8s"
	"github.com/kluctl/kluctl/v2/pkg/kluctl_jinja2"
	"github.com/kluctl/kluctl/v2/pkg/kluctl_project"
	"github.com/kluctl/kluctl/v2/pkg/kluctl_project/target-context"
	"github.com/kluctl/kluctl/v2/pkg/oci/auth_provider"
	"github.com/kluctl/kluctl/v2/pkg/prompts"
	"github.com/kluctl/kluctl/v2/pkg/repocache"
	"github.com/kluctl/kluctl/v2/pkg/results"
	"github.com/kluctl/kluctl/v2/pkg/utils"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/clientcmd/api"
	client2 "sigs.k8s.io/controller-runtime/pkg/client"
)

func withKluctlProjectFromArgs(ctx context.Context, kubeconfigFlags *args.KubeconfigFlags, projectFlags args.ProjectFlags,
	argsFlags *args.ArgsFlags,
	gitCredentials *args.GitCredentials,
	helmCredentials *args.HelmCredentials,
	registryCredentials *args.RegistryCredentials,
	internalDeploy bool, strictTemplates bool, forCompletion bool, cb func(ctx context.Context, p *kluctl_project.LoadedKluctlProject) error) error {
	if projectFlags.ProjectUrl != "" && projectFlags.ProjectDir.ProjectDir != "" {
		return fmt.Errorf("--project-url and --project-dir cannot be used together")
	}

	ctx, cancel := context.WithTimeout(ctx, projectFlags.Timeout)
	defer cancel()

	sshPool := &ssh_pool.SshPool{}

	sourceOverrides, err := projectFlags.SourceOverrides.ParseOverrides(ctx)
	if err != nil {
		return err
	}

	messageCallbacks := &messages.MessageCallbacks{
		WarningFn:            func(s string) { status.Warning(ctx, s) },
		TraceFn:              func(s string) { status.Trace(ctx, s) },
		AskForPasswordFn:     func(s string) (string, error) { return prompts.AskForPassword(ctx, s) },
		AskForConfirmationFn: func(s string) bool { return prompts.AskForConfirmation(ctx, s) },
	}
	gitAuth := auth.NewDefaultAuthProviders("KLUCTL_GIT", messageCallbacks)
	ociAuth := auth_provider.NewDefaultAuthProviders("KLUCTL_REGISTRY")
	helmAuth := helm_auth.NewDefaultAuthProviders("KLUCTL_HELM")
	if x, err := gitCredentials.BuildAuthProvider(ctx); err != nil {
		return err
	} else {
		gitAuth.RegisterAuthProvider(x, false)
	}
	if x, err := helmCredentials.BuildAuthProvider(ctx); err != nil {
		return err
	} else {
		helmAuth.RegisterAuthProvider(x, false)
	}
	if x, err := registryCredentials.BuildAuthProvider(ctx); err != nil {
		return err
	} else {
		ociAuth.RegisterAuthProvider(x, false)
	}

	gitRp := repocache.NewGitRepoCache(ctx, sshPool, gitAuth, sourceOverrides, projectFlags.GitCacheUpdateInterval)
	defer gitRp.Clear()

	ociRp := repocache.NewOciRepoCache(ctx, ociAuth, sourceOverrides, projectFlags.GitCacheUpdateInterval)
	defer ociRp.Clear()

	var projectDir, repoRoot string
	if projectFlags.ProjectUrl != "" {
		projectDir, err = ociRp.GetExtractedDirForURL(projectFlags.ProjectUrl)
		if err != nil {
			return fmt.Errorf("loading --project-url: %w", err)
		}
	} else {
		projectDir, err = projectFlags.ProjectDir.GetProjectDir()
		if err != nil {
			return err
		}
		if !internalDeploy {
			repoRoot, err = git.DetectGitRepositoryRoot(projectDir)
			if err != nil {
				status.Warning(ctx, "Failed to detect git project root. This might cause follow-up errors")
			}
		}
	}
	if repoRoot == "" {
		repoRoot = projectDir
	}

	globalFlags := getCobraGlobalFlags(ctx)
	j2, err := kluctl_jinja2.NewRenderer(ctx, kluctl_jinja2.RendererOptions{
		Strict:                strictTemplates,
		UseSystemPython:       globalFlags.UseSystemPython,
		ExperimentalMiniJinja: globalFlags.ExperimentalMinijinja,
	})
	if err != nil {
		return err
	}
	defer j2.Close()

	externalArgs, err := argsFlags.LoadArgs()
	if err != nil {
		return err
	}

	loadArgs := kluctl_project.LoadKluctlProjectArgs{
		RepoRoot:                 repoRoot,
		ProjectDir:               projectDir,
		ProjectConfig:            projectFlags.ProjectConfig.String(),
		ExternalArgs:             externalArgs,
		GitRP:                    gitRp,
		OciRP:                    ociRp,
		OciAuthProvider:          ociAuth,
		HelmAuthProvider:         helmAuth,
		ClientConfigGetter:       clientConfigGetter(kubeconfigFlags),
		SkipK8sConfig:            forCompletion,
		OverrideTargetKubeconfig: kubeconfigFlags != nil && kubeconfigFlags.Kubeconfig.String() != "",
	}

	p, err := kluctl_project.LoadKluctlProject(ctx, loadArgs, j2)
	if err != nil {
		return err
	}

	return cb(ctx, p)
}

type projectTargetCommandArgs struct {
	projectFlags         args.ProjectFlags
	kubeconfigFlags      args.KubeconfigFlags
	targetFlags          args.TargetFlags
	argsFlags            args.ArgsFlags
	imageFlags           args.ImageFlags
	inclusionFlags       args.InclusionFlags
	gitCredentials       args.GitCredentials
	helmCredentials      args.HelmCredentials
	registryCredentials  args.RegistryCredentials
	dryRunArgs           *args.DryRunFlags
	renderOutputDirFlags args.RenderOutputDirFlags
	commandResultFlags   *args.CommandResultFlags

	discriminator string

	internalDeploy    bool
	forCompletion     bool
	offlineKubernetes bool
	kubernetesVersion string
}

type commandCtx struct {
	targetCtx *target_context.TargetContext
	images    *deployment.Images

	resultId            string
	resultStore         results.ResultStore
	resultStoreRequired bool
}

func withProjectCommandContext(ctx context.Context, args projectTargetCommandArgs, cb func(cmdCtx *commandCtx) error) error {
	return withKluctlProjectFromArgs(ctx, &args.kubeconfigFlags, args.projectFlags, &args.argsFlags, &args.gitCredentials, &args.helmCredentials, &args.registryCredentials, args.internalDeploy, true, false, func(ctx context.Context, p *kluctl_project.LoadedKluctlProject) error {
		return withProjectTargetCommandContext(ctx, args, p, cb)
	})
}

func withProjectTargetCommandContext(ctx context.Context, args projectTargetCommandArgs, p *kluctl_project.LoadedKluctlProject, cb func(cmdCtx *commandCtx) error) error {
	tmpDir, err := os.MkdirTemp(utils.GetTmpBaseDir(ctx), "project-")
	if err != nil {
		return fmt.Errorf("creating temporary project directory failed: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	images, err := deployment.NewImages()
	if err != nil {
		return err
	}
	fixedImages, err := args.imageFlags.LoadFixedImagesFromArgs()
	if err != nil {
		return err
	}
	images.PrependFixedImages(fixedImages)

	inclusion, err := args.inclusionFlags.ParseInclusionFromArgs()
	if err != nil {
		return err
	}

	renderOutputDir := args.renderOutputDirFlags.RenderOutputDir
	if renderOutputDir == "" {
		tmpDir, err := os.MkdirTemp(tmpDir, "rendered")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmpDir)
		renderOutputDir = tmpDir
	}

	targetParams := target_context.TargetContextParams{
		TargetName:         args.targetFlags.Target,
		TargetNameOverride: args.targetFlags.TargetNameOverride,
		ContextOverride:    args.targetFlags.Context,
		Discriminator:      args.discriminator,
		OfflineK8s:         args.offlineKubernetes,
		K8sVersion:         args.kubernetesVersion,
		DryRun:             args.dryRunArgs == nil || args.dryRunArgs.DryRun || args.forCompletion,
		Images:             images,
		Inclusion:          inclusion,
		OciAuthProvider:    p.LoadArgs.OciAuthProvider,
		HelmAuthProvider:   p.LoadArgs.HelmAuthProvider,
		RenderOutputDir:    renderOutputDir,
	}

	commandResultId := uuid.NewString()

	clientConfig, contextName, err := p.LoadK8sConfig(ctx, targetParams.TargetName, targetParams.ContextOverride, targetParams.OfflineK8s)
	if err != nil {
		return err
	}

	namespace, err := p.ResolveTargetNamespace(targetParams.TargetName, args.targetFlags.Namespace)
	if err != nil {
		return err
	}
	if namespace != "" {
		if err := k8s.ValidateNamespace(namespace); err != nil {
			return err
		}
		if clientConfig == nil && !args.forCompletion {
			return fmt.Errorf("namespace mode requires Kubernetes API discovery and cannot be used offline")
		}
		if flags := args.commandResultFlags; flags != nil && flags.CommandResultNamespace != "" && flags.CommandResultNamespace != namespace {
			return fmt.Errorf("--command-result-namespace must match the effective namespace in namespace mode")
		}
	}

	var k *k8s.K8sCluster
	var resultStore results.ResultStore
	if clientConfig != nil {
		discovery, mapper, err := k8s.CreateDiscoveryAndMapper(ctx, clientConfig)
		if err != nil {
			return err
		}

		s := status.Start(ctx, fmt.Sprintf("Initializing k8s client"))
		k, err = k8s.NewK8sCluster(ctx, clientConfig, discovery, mapper, targetParams.DryRun)
		if err != nil {
			s.Failed()
			return err
		}
		k.Namespace = namespace
		s.Success()

		resultStore, err = buildResultStoreRW(ctx, clientConfig, mapper, args.commandResultFlags, namespace, false)
		if err != nil {
			return err
		}
	}

	targetCtx, err := target_context.NewTargetContext(ctx, p, contextName, k, targetParams)
	if err != nil {
		return err
	}

	if !args.forCompletion {
		err = targetCtx.DeploymentCollection.Prepare()
		if err != nil {
			return err
		}
	}
	cmdCtx := &commandCtx{
		targetCtx:           targetCtx,
		images:              images,
		resultId:            commandResultId,
		resultStore:         resultStore,
		resultStoreRequired: namespace != "" || (args.commandResultFlags != nil && args.commandResultFlags.CommandResultNamespace != ""),
	}

	return cb(cmdCtx)
}

func clientConfigGetter(kubeconfigFlags *args.KubeconfigFlags) func(context *string) (*rest.Config, *api.Config, error) {
	return func(context *string) (*rest.Config, *api.Config, error) {
		configLoadingRules := clientcmd.NewDefaultClientConfigLoadingRules()
		if kubeconfigFlags != nil {
			configLoadingRules.ExplicitPath = kubeconfigFlags.Kubeconfig.String()
		}
		configOverrides := &clientcmd.ConfigOverrides{}
		if context != nil {
			configOverrides.CurrentContext = *context
		}
		clientConfig := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(configLoadingRules, configOverrides)
		rawConfig, err := clientConfig.RawConfig()
		if err != nil {
			return nil, nil, err
		}
		if context != nil {
			rawConfig.CurrentContext = *context
		}
		restConfig, err := clientConfig.ClientConfig()
		if err != nil {
			return nil, nil, err
		}
		return restConfig, &rawConfig, nil
	}
}

func buildResultStoreRO(ctx context.Context, restConfig *rest.Config, mapper meta.RESTMapper, flags *args.CommandResultReadOnlyFlags) (results.ResultStore, error) {
	if flags == nil {
		return nil, nil
	}

	restConfig = k8s.WrapConfigWithAccessDeniedLogger(ctx, restConfig)

	c, err := client2.NewWithWatch(restConfig, client2.Options{
		Mapper: mapper,
	})
	if err != nil {
		return nil, err
	}

	resultStore, err := results.NewResultStoreSecrets(ctx, restConfig, c, false, flags.CommandResultNamespace, 0, 0)
	if err != nil {
		return nil, err
	}

	return resultStore, nil
}

func buildResultStoreRW(ctx context.Context, restConfig *rest.Config, mapper meta.RESTMapper, flags *args.CommandResultFlags, namespace string, startCleanup bool) (results.ResultStore, error) {
	if flags == nil || !flags.WriteCommandResult {
		return nil, nil
	}

	restConfig = k8s.WrapConfigWithAccessDeniedLogger(ctx, restConfig)

	c, err := client2.NewWithWatch(restConfig, client2.Options{
		Mapper: mapper,
	})
	if err != nil {
		return nil, err
	}

	resultNamespace := flags.CommandResultNamespace
	if resultNamespace == "" {
		resultNamespace = namespace
		if resultNamespace == "" {
			resultNamespace = "kluctl-results"
		}
	}
	if err := k8s.ValidateNamespace(resultNamespace); err != nil {
		return nil, err
	}
	resultStore, err := results.NewResultStoreSecretsWithOptions(ctx, restConfig, c, results.ResultStoreSecretsOptions{
		Namespace: resultNamespace, DeploymentNamespace: namespace, AllowWrite: true,
		KeepCommandResultsCount: flags.KeepCommandResultsCount, KeepValidateResultsCount: flags.KeepValidateResultsCount,
	})
	if err != nil {
		return nil, err
	}

	if startCleanup {
		err = resultStore.StartCleanupOrphans()
		if err != nil {
			return nil, err
		}
	}

	return resultStore, nil
}
