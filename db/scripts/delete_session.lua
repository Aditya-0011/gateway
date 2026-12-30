redis.call("DEL", KEYS[1])
redis.call("SREM", KEYS[2], ARGV[1])
local live = false
for _, sid in ipairs(redis.call("SMEMBERS", KEYS[2])) do
	if redis.call("EXISTS", ARGV[2] .. sid) == 1 then
		live = true
	else
		redis.call("SREM", KEYS[2], sid)
	end
end
if not live then
	redis.call("DEL", KEYS[3])
end
return 1
