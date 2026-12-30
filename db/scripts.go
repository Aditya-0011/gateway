package db

import (
	_ "embed"

	driver "github.com/redis/go-redis/v9"
)

var (
	//go:embed scripts/sliding_window.lua
	slidingWindowSource string

	//go:embed scripts/origin_allowed.lua
	originAllowedSource string

	//go:embed scripts/create_session.lua
	createSessionSource string

	//go:embed scripts/touch_session.lua
	touchSessionSource string

	//go:embed scripts/list_sessions.lua
	listSessionsSource string

	//go:embed scripts/delete_session.lua
	deleteSessionSource string

	//go:embed scripts/delete_sessions.lua
	deleteSessionsSource string
)

var (
	slidingWindowScript  = driver.NewScript(slidingWindowSource)
	originAllowedScript  = driver.NewScript(originAllowedSource)
	createSessionScript  = driver.NewScript(createSessionSource)
	touchSessionScript   = driver.NewScript(touchSessionSource)
	listSessionsScript   = driver.NewScript(listSessionsSource)
	deleteSessionScript  = driver.NewScript(deleteSessionSource)
	deleteSessionsScript = driver.NewScript(deleteSessionsSource)
)
