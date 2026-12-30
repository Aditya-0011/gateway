local removed = 0
for _, sid in ipairs(redis.call("SMEMBERS", KEYS[1])) do
	if sid ~= ARGV[2] then
		redis.call("DEL", ARGV[1] .. sid)
		redis.call("SREM", KEYS[1], sid)
		removed = removed + 1
	end
end
if ARGV[2] == "" then
	redis.call("DEL", KEYS[1], KEYS[2])
end
return removed
