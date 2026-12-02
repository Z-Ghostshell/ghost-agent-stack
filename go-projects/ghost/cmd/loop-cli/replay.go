package main

import (
	"github.com/Z-Ghostshell/ghost-agent-stack/ghost/internal/replay"
)

func runReplay(inputPath string, manifests []string, remoteURL, outputPath, outputDir string,
	compareResult, noLLM, verbose bool, providerName, modelName string, maxIter, maxRetries int) error {

	return replay.Run(replay.Config{
		InputPath:     inputPath,
		Manifests:     manifests,
		RemoteURL:     remoteURL,
		OutputPath:    outputPath,
		OutputDir:     outputDir,
		CompareResult: compareResult,
		NoLLM:         noLLM,
		Verbose:       verbose,
		ProviderName:  providerName,
		ModelName:     modelName,
		MaxIter:       maxIter,
		MaxRetries:    maxRetries,
	})
}
