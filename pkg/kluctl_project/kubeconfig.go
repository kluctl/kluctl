package kluctl_project

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/getsops/sops/v3/cmd/sops/formats"
	"github.com/kluctl/kluctl/v2/pkg/sops"
	"github.com/kluctl/kluctl/v2/pkg/sops/decryptor"
	"github.com/kluctl/kluctl/v2/pkg/types"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

func (p *LoadedKluctlProject) loadTargetKubeconfig(ctx context.Context, target *types.Target, contextOverride *string) (*rest.Config, string, error) {
	source := target.Kubeconfig
	rootDir := p.LoadArgs.RepoRoot
	baseDir := p.LoadArgs.ProjectDir
	if rootDir == "" {
		rootDir = baseDir
	}
	path := source.Path
	if source.Git != nil {
		if path != "" {
			return nil, "", fmt.Errorf("set either kubeconfig.path or kubeconfig.git, not both")
		}
		path = source.Git.Path
	}
	path = filepath.FromSlash(path)
	if path == "" || filepath.IsAbs(path) || filepath.VolumeName(path) != "" {
		return nil, "", fmt.Errorf("kubeconfig path must be a non-empty relative file path")
	}

	if source.Git != nil {
		if source.Git.Url == nil {
			return nil, "", fmt.Errorf("kubeconfig.git.url is required")
		}
		entry, err := p.GitRP.GetEntry(source.Git.Url.String())
		if err != nil {
			return nil, "", err
		}
		rootDir, _, err = entry.GetClonedDir(source.Git.Ref)
		if err != nil {
			return nil, "", err
		}
		baseDir = rootDir
	}

	relPath, err := filepath.Rel(rootDir, filepath.Join(baseDir, path))
	if err != nil {
		return nil, "", err
	}
	data, err := readKubeconfig(rootDir, relPath)
	if err != nil {
		return nil, "", fmt.Errorf("reading kubeconfig %q: %w", path, err)
	}
	if sops.IsMaybeSopsFile(data) {
		// The kubeconfig must be decrypted before a client for the target cluster exists.
		d, err := p.BuildSopsDecrypter(ctx, rootDir, nil, target)
		if err != nil {
			return nil, "", err
		}
		d.RequireSopsMAC()
		format := formats.Yaml
		if strings.EqualFold(filepath.Ext(path), ".json") {
			format = formats.Json
		}
		data, _, err = sops.MaybeDecrypt(d, data, format, format)
		if err != nil {
			return nil, "", fmt.Errorf("decrypting kubeconfig %q: %w", path, err)
		}
	}

	return LoadKubeconfigFromBytes(data, contextOverride)
}

func readKubeconfig(rootDir, path string) ([]byte, error) {
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()

	info, err := root.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("expected a regular file")
	}
	f, err := root.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, decryptor.MaxEncryptedFileSize+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > decryptor.MaxEncryptedFileSize {
		return nil, fmt.Errorf("file is larger than %d bytes", decryptor.MaxEncryptedFileSize)
	}
	return data, nil
}

var errUnsupportedKubeconfig = errors.New("unsupported kubeconfig configuration")

// LoadKubeconfigFromBytes loads the selected context from the supplied data.
func LoadKubeconfigFromBytes(data []byte, contextOverride *string) (*rest.Config, string, error) {
	raw, err := clientcmd.Load(data)
	if err != nil {
		// Decoder errors may contain parts of the kubeconfig, including credentials.
		return nil, "", fmt.Errorf("invalid kubeconfig YAML or JSON")
	}
	if contextOverride != nil {
		raw.CurrentContext = *contextOverride
	}
	name := raw.CurrentContext
	if name == "" {
		return nil, "", fmt.Errorf("kubeconfig has no current context; select a context explicitly")
	}
	kubeContext := raw.Contexts[name]
	if kubeContext == nil {
		return nil, "", fmt.Errorf("context %q does not exist in the kubeconfig", name)
	}

	if user := raw.AuthInfos[kubeContext.AuthInfo]; user != nil {
		if user.Exec != nil || user.AuthProvider != nil || user.ClientCertificate != "" || user.ClientKey != "" || user.TokenFile != "" {
			return nil, "", errUnsupportedKubeconfig
		}
	}
	if cluster := raw.Clusters[kubeContext.Cluster]; cluster != nil && cluster.CertificateAuthority != "" {
		return nil, "", errUnsupportedKubeconfig
	}

	cfg, err := clientcmd.NewNonInteractiveClientConfig(*raw, name, &clientcmd.ConfigOverrides{}, nil).ClientConfig()
	if err != nil {
		return nil, "", err
	}
	return cfg, name, nil
}
