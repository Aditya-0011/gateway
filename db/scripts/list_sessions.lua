local result = {}
for _, sid in ipairs(redis.call("SMEMBERS", KEYS[1])) do
	local fields = redis.call("HMGET", ARGV[1] .. sid, "created", "last", "ip", "ua")
	if fields[1] then
		for _, value in ipairs({sid, fields[1], fields[2] or "", fields[3] or "", fields[4] or ""}) do
			table.insert(result, value)
		end
	else
		redis.call("SREM", KEYS[1], sid)
	end
end
return result
