-- quote_fold.lua
-- Folds the quoted reply history at the bottom of an email ("On Mon, Jane
-- wrote:", "> ..." lines, Outlook "Original Message" blocks) into a single
-- line, so long threads show only what is new.

local matcha = require("matcha")

local cfg = matcha.settings({
    min_lines = {
        type        = "number",
        default     = 4,
        label       = "Minimum quoted lines",
        description = "Only fold quoted history that is at least this many lines long.",
    },
})

local ATTRIBUTION = {
    "^On .+wrote:$",
    "^Le .+a écrit ?:$",
    "^Am .+schrieb.*:$",
    "^El .+escribió:$",
    "^Il .+ha scritto:$",
    "^Op .+schreef.*:$",
    "^%-+ ?Original Message ?%-+$",
}

local function plain(line)
    local s = line:gsub("\27%].-\27\\", ""):gsub("\27%].-\7", ""):gsub("\27%[[%d;:?]*[%a@]", "")
    return (s:gsub("^%s+", ""):gsub("%s+$", ""))
end

local function is_attribution(lines, i)
    local line = lines[i]
    for _, p in ipairs(ATTRIBUTION) do
        if line:find(p) then return true end
    end
    -- Long "On ..., Jane <jane@example.com>" attributions often wrap before "wrote:".
    if line:find("^On ") and lines[i + 1] and lines[i + 1]:find("wrote:$") then return true end
    -- Outlook headers: "From: ..." followed shortly by "Sent:" or "Date:",
    -- unless they open a forwarded message, which is the actual content.
    if line:find("^From: ") and not (lines[i - 1] or ""):lower():find("forward") then
        for j = i + 1, math.min(i + 3, #lines) do
            if lines[j]:find("^Sent: ") or lines[j]:find("^Date: ") then return true end
        end
    end
    return false
end

-- Returns the index where the trailing quoted history starts, or nil.
local function fold_start(lines)
    for i = 2, #lines do
        if is_attribution(lines, i) then return i end
    end
    local start
    for i = #lines, 2, -1 do
        local l = lines[i]
        if l:find("^>") then
            start = i
        elseif l ~= "" then
            break
        end
    end
    return start
end

matcha.on("email_body_render", function(_, rendered)
    local raw_lines, lines = {}, {}
    for line in (rendered .. "\n"):gmatch("(.-)\r?\n") do
        raw_lines[#raw_lines + 1] = line
        lines[#lines + 1] = plain(line)
    end

    local start = fold_start(lines)
    if not start then return nil end

    local hidden = 0
    for i = start, #lines do
        if lines[i] ~= "" then hidden = hidden + 1 end
    end
    if hidden < cfg.min_lines then return nil end

    local keep = start - 1
    while keep > 0 and lines[keep] == "" do keep = keep - 1 end
    if keep == 0 then return nil end

    local label = string.format("%d quoted line%s hidden", hidden, hidden == 1 and "" or "s")

    local out = { table.concat(raw_lines, "\n", 1, keep), "" }
    out[#out + 1] = matcha.style("  ┄┄ ", { color = "240" })
        .. matcha.style(label, { color = "245", italic = true })
        .. matcha.style(" ┄┄", { color = "240" })
    return table.concat(out, "\n")
end)
