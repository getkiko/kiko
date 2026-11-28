// Package subscription reads proxy share links and subscription bodies.
//
// ParseLink and ParseSubscription read share links (ss, vmess, vless,
// trojan, hysteria2, tuic, anytls) as Nodes, sing-box outbounds whose
// options are flattened to dotted keys ("tls.server_name"), and
// FormatOutboundLink writes such a node back as a link. Convert turns a
// whole subscription body — sing-box JSON, a Clash YAML configuration,
// SIP008 JSON or share links, plain or Base64 — into a sing-box
// configuration of outbounds, which ParseSingBoxConfig reads as Nodes;
// LinkOutbound and Outbounds give the outbounds of a link or a body as
// JSON objects. ParseInfo reads a Subscription-Userinfo header.
//
// The package needs nothing beyond the standard library and package jsv.
package subscription
