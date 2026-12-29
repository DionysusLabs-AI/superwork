package main

import (
	"log"

	"superwork/internal/pluginapps/bidding"
	"superwork/internal/pluginlib"
)

func main() {
	srv, err := pluginlib.NewServer(pluginlib.Options{
		Key:         pluginlib.EnvOr("PLUGIN_KEY", "bidding"),
		Title:       pluginlib.EnvOr("PLUGIN_TITLE", "招投标审核"),
		Description: pluginlib.EnvOr("PLUGIN_DESC", "按项目/标段管理招标与投标文件，逐项审查合规性与响应性，清标评分由代码确定性复算并导出报告。"),
		Version:     pluginlib.EnvOr("PLUGIN_VERSION", "1.0.0"),
		Token:       pluginlib.EnvOr("PLUGIN_TOKEN", "superwork-plugin-token"),
		DSN:         pluginlib.EnvOr("DATABASE_URL", "postgres://superwork:superwork@postgres:5432/superwork?sslmode=disable"),
		SDKURL:      pluginlib.EnvOr("KERNEL_SDK_URL", "http://superwork:8080/api/v1/plugin-sdk"),
		UIDir:       pluginlib.EnvOr("PLUGIN_UI_DIR", "/app/ui"),
	})
	if err != nil {
		log.Fatalf("init plugin: %v", err)
	}
	if _, err := bidding.New(srv); err != nil {
		log.Fatalf("init bidding plugin: %v", err)
	}
	if err := srv.Run(); err != nil {
		log.Fatalf("plugin server: %v", err)
	}
}
