-- SPDX-License-Identifier: GPL-3.0-only
-- PassWall2 26.12.1-1, 73964c0cc6e7adddfa96a728515c5a7eb936dd0c.
-- Authors: xiaorouji, Openwrt-Passwall Organization and contributors.
-- Extracted from api.lua and subscribe.lua by generate-parser.mjs.
-- Local adapter restricts input to native Xray VLESS / REALITY over RAW TCP.
function UrlDecode(szText)
	if type(szText) ~= "string" then return "" end
	return szText and szText:gsub("%+", " "):gsub("%%(%x%x)", function(h)
		return string.char(tonumber(h, 16))
	end) or nil
end
function trim(s)
	if type(s) ~= "string" then return "" end
	local i, j = 1, #s
	while i <= j and s:byte(i) <= 32 do i = i + 1 end
	while j >= i and s:byte(j) <= 32 do j = j - 1 end
	if i > j then return "" end
	return s:sub(i, j)
end

function split(full, sep)
	if full then
		full = full:gsub("%z", "") -- This is not very clear; sometimes it ends with a `\0`.
		local off, result = 1, {}
		while true do
			local nStart, nEnd = full:find(sep, off)
			if not nEnd then
				local res = string.sub(full, off, string.len(full))
				if #res > 0 then -- Filter out `\0`
					table.insert(result, res)
				end
				break
			else
				table.insert(result, string.sub(full, off, nStart - 1))
				off = nEnd + 1
			end
		end
		return result
	end
	return {}
end
local api = { trim = trim }
local function parse_host_port(host_port, default_port)
	local authority = (host_port or ""):gsub("/.*$", "")
	local address, port = authority:match("^%[([^%]]+)%]:(.*)$")
	if not address then
		address = authority:match("^%[([^%]]+)%]$")
	end
	if not address then
		address, port = authority:match("^([^:]+):(.*)$")
	end
	return address or authority, (port and port ~= "") and port or default_port
end

local function parse_raw_http_list(value)
	if not value or value == "" then return nil end
	-- v2rayN shares RAW HTTP Host and Path lists as comma-separated strings.
	local items = type(value) == "string" and split(value, ",") or value
	if type(items) ~= "table" then return nil end
	local values = {}
	for _, item in ipairs(items) do
		item = api.trim(item)
		if item ~= "" then values[#values + 1] = item end
	end
	return #values > 0 and values or nil
end
function import_vless(content)
	local result = { type = "Xray" }
	local sub_allowinsecure = false
	result.protocol = "vless"
	local alias = ""
	if content:find("#") then
		local idx_sp = content:find("#")
		alias = content:sub(idx_sp + 1, -1)
		content = content:sub(0, idx_sp - 1)
	end
	result.remarks = UrlDecode(alias)
	if content:find("@") then
		local Info = split(content, "@")
		result.uuid = UrlDecode(Info[1])
		local port = "443"
		Info[2] = (Info[2] or ""):gsub("/%?", "?")
		local query = split(Info[2], "%?")
		local host_port = query[1]
		local params = {}
		for _, v in pairs(split(query[2], '&')) do
			local s = v:find("=", 1, true)
			if s and s > 1 then
				params[v:sub(1, s - 1)] = UrlDecode(v:sub(s + 1))
			end
		end
		result.address, port = parse_host_port(host_port, port)

		if not params.type then params.type = "tcp" end
		params.type = string.lower(params.type)
		if ({ xhttp=true, kcp=true, mkcp=true })[params.type] and result.type ~= "Xray" and has_xray then
			result.type = "Xray"
		end
		if result.type == "sing-box" and params.type == "raw" then
			params.type = "tcp"
		elseif result.type == "Xray" and params.type == "tcp" then
			params.type = "raw"
		end
		if params.type == "h2" or params.type == "http" then
			params.type = "http"
			result.transport = (result.type == "Xray") and "xhttp" or "http"
		else
			result.transport = params.type
		end
		if params.type == 'ws' then
			result.ws_host = params.host
			result.ws_path = params.path
		end
		if params.type == "http" then
			if result.type == "sing-box" then
				result.transport = "http"
				result.http_host = (params.host and params.host ~= "") and { params.host } or nil
				result.http_path = params.path
			elseif result.type == "Xray" then
				result.transport = "xhttp"
				result.xhttp_mode = "stream-one"
				result.xhttp_host = params.host
				result.xhttp_path = params.path
			end
		end
		if params.type == 'raw' or params.type == 'tcp' then
			result.tcp_guise = params.headerType or "none"
			if result.tcp_guise == "http" then
				result.tcp_guise_http_host = parse_raw_http_list(params.host)
				result.tcp_guise_http_path = parse_raw_http_list(params.path)
			end
		end
		if params.type == 'kcp' or params.type == 'mkcp' then
			result.transport = "mkcp"
			result.mkcp_guise = params.headerType or "none"
			result.mkcp_seed = params.seed
		end
		if params.type == 'quic' then
			result.quic_guise = params.headerType or "none"
			result.quic_key = params.key
			result.quic_security = params.quicSecurity or "none"
		end
		if params.type == 'grpc' then
			if params.path then result.grpc_serviceName = params.path end
			if params.serviceName then result.grpc_serviceName = params.serviceName end
			result.grpc_mode = params.mode or "gun"
		end
		if params.type == 'xhttp' or params.type == 'splithttp' then
			result.xhttp_host = params.host
			result.xhttp_path = params.path
			result.xhttp_mode = params.mode or "auto"
			result.use_xhttp_extra = (params.extra and params.extra ~= "") and "1" or nil
			result.xhttp_extra = (params.extra and params.extra ~= "") and api.base64Encode(params.extra) or nil
			local success, Data = pcall(jsonParse, params.extra)
			if success and Data then
				local address = (Data.extra and Data.extra.downloadSettings and Data.extra.downloadSettings.address)
						or (Data.downloadSettings and Data.downloadSettings.address)
				result.download_address = (address and address ~= "") and address:gsub("^%[", ""):gsub("%]$", "") or nil
			end
		end
		if params.type == 'httpupgrade' then
			result.httpupgrade_host = params.host
			result.httpupgrade_path = params.path
		end
		result.encryption = params.encryption or "none"
		result.flow = params.flow

		if (not params.security or params.security == "") and params.flow then
			params.security = "tls"
		end

		result.tls = "0"
		if params.security == "tls" or params.security == "reality" then
			result.tls = "1"
			result.tls_serverName = (params.sni and params.sni ~= "") and params.sni or params.host
			result.alpn = params.alpn
			if params.fp and params.fp ~= "" then
				result.utls = "1"
				result.fingerprint = params.fp
			end
			if params.ech and params.ech ~= "" then
				result.ech = "1"
				result.ech_config = params.ech
			end
			result.tls_pinSHA256 = params.pcs
			result.tls_CertByName = params.vcn
			if params.security == "reality" then
				result.reality = "1"
				result.reality_publicKey = params.pbk or nil
				result.reality_shortId = params.sid or nil
				result.reality_spiderX = params.spx or nil
				result.use_mldsa65Verify = (params.pqv and params.pqv ~= "") and "1" or nil
				result.reality_mldsa65Verify = params.pqv or nil
			end
			local insecure = params.allowinsecure or params.allowInsecure or params.insecure
			result.tls_allowInsecure = (insecure == "1" or insecure == "0") and insecure or (sub_allowinsecure and "1" or "0")
		end

		result.port = port
		result.tcp_fast_open = params.tfo
		result.use_finalmask = (params.fm and params.fm ~= "") and "1" or nil
		result.finalmask = (params.fm and params.fm ~= "") and api.base64Encode(params.fm) or nil

		if result.type == "sing-box" and (result.transport == "mkcp" or result.transport == "xhttp") then
			log(2, i18n.translatef("Skip node: %s. Because Sing-Box does not support the %s protocol's %s transmission method, Xray needs to be used instead.", result.remarks, szType, result.transport))
			return nil
		end
	end
	return result
end
