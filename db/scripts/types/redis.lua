---@meta

---@type string[]
KEYS = {}

---@type string[]
ARGV = {}

---@class redis
redis = {}

---@param command string
---@param ... string|number
---@return any
function redis.call(command, ...) end

---@param command string
---@param ... string|number
---@return any
function redis.pcall(command, ...) end

---@param message string
---@return { err: string }
function redis.error_reply(message) end

---@param message string
---@return { ok: string }
function redis.status_reply(message) end
