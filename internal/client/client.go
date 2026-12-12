// Package Client provides a Kubernetes clientset to work inside a pod or locally
package client

import (
	"fmt"
	"path/filepath"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/util/homedir"
)

func NewClient() (kubernetes.Interface, error) {
	cfg, err := restConfig()
	if err != nil {
		return nil, err
	}
	c, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, fmt.Errorf("create clientset: %w", err)
	}

	return c, nil
}

func restConfig() (*rest.Config, error) {
	// load the in-cluster config for inside cluster client
	if cfg, err := rest.InClusterConfig(); err == nil {
		return cfg, nil
	}

	// load the kubeconfig from the home path for local client
	kubeconfig := filepath.Join(homedir.HomeDir(), ".kube", "config")
	cfg, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		return nil, fmt.Errorf("not in a cluster and can't load kubeconfig %s: %w", kubeconfig, err)
	}
	return cfg, nil
}
