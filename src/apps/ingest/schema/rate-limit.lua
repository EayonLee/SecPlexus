local limit = tonumber(ARGV[1])
local rate = tonumber(ARGV[2])
local stamp = redis.call('TIME')
local now = tonumber(stamp[1]) * 1000 + math.floor(tonumber(stamp[2]) / 1000)
local bucket = redis.call('HMGET', KEYS[1], 'tokens', 'stamp')
local tokens = tonumber(bucket[1]) or limit
local then_ms = tonumber(bucket[2]) or now
tokens = math.min(limit, tokens + math.max(0, now - then_ms) * rate / 1000)
local allowed = 0
if tokens >= 1 then
  tokens = tokens - 1
  allowed = 1
end
redis.call('HSET', KEYS[1], 'tokens', tokens, 'stamp', now)
redis.call('EXPIRE', KEYS[1], math.ceil(limit / rate) + 60)
return allowed
