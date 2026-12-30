if redis.call("EXISTS", KEYS[1]) == 0 then
	return -1
end
return redis.call("SISMEMBER", KEYS[1], ARGV[1])
