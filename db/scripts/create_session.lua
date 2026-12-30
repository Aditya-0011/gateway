redis.call("HSET", KEYS[1], "created", ARGV[1], "last", ARGV[1], "ip", ARGV[2], "ua", ARGV[3])
redis.call("EXPIRE", KEYS[1], ARGV[4])
redis.call("SADD", KEYS[2], ARGV[6])
redis.call("EXPIRE", KEYS[2], ARGV[5])
return 1
