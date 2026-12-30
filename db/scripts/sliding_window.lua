local current = tonumber(redis.call("GET", KEYS[1]) or "0")
local previous = tonumber(redis.call("GET", KEYS[2]) or "0")
local limit = tonumber(ARGV[1])
local window_ms = tonumber(ARGV[2])
local elapsed_ms = tonumber(ARGV[3])

local estimated = previous * (window_ms - elapsed_ms) / window_ms + current
if estimated >= limit then
	return {0, 0}
end

current = redis.call("INCR", KEYS[1])
if current == 1 then
	redis.call("PEXPIRE", KEYS[1], window_ms * 2)
end

return {1, math.max(limit - math.ceil(estimated) - 1, 0)}
