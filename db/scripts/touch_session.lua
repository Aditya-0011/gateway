local created = redis.call("HGET", KEYS[1], "created")
if not created then
	return false
end
if tonumber(ARGV[1]) - tonumber(created) > tonumber(ARGV[3]) then
	redis.call("DEL", KEYS[1])
	redis.call("SREM", KEYS[2], ARGV[4])
	return false
end
redis.call("HSET", KEYS[1], "last", ARGV[1])
redis.call("EXPIRE", KEYS[1], ARGV[2])
local authz = redis.call("GET", KEYS[3])
return {created, authz or ""}
