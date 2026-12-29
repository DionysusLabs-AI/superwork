package main

import (
	"log"

	"superwork/internal/pluginapps/contract"
	"superwork/internal/pluginlib"
)

func main() {
	srv, err := pluginlib.NewServer(pluginlib.Options{
		Key:         pluginlib.EnvOr("PLUGIN_KEY", "contract-review"),
		Title:       pluginlib.EnvOr("PLUGIN_TITLE", "合同审查"),
		Description: pluginlib.EnvOr("PLUGIN_DESC", "上传合同，按法律法规、公司制度与范本逐项审查并定位原文，支持逐项处置与导出 Word 报告。"),
		Version:     pluginlib.EnvOr("PLUGIN_VERSION", "1.0.0"),
		Token:       pluginlib.EnvOr("PLUGIN_TOKEN", "superwork-plugin-token"),
		DSN:         pluginlib.EnvOr("DATABASE_URL", "postgres://superwork:superwork@postgres:5432/superwork?sslmode=disable"),
		SDKURL:      pluginlib.EnvOr("KERNEL_SDK_URL", "http://superwork:8080/api/v1/plugin-sdk"),
		UIDir:       pluginlib.EnvOr("PLUGIN_UI_DIR", "/app/ui"),
	})
	if err != nil {
		log.Fatalf("init plugin: %v", err)
	}
	if _, err := contract.New(srv); err != nil {
		log.Fatalf("init contract plugin: %v", err)
	}
	if err := srv.Run(); err != nil {
		log.Fatalf("plugin server: %v", err)
	}
}
