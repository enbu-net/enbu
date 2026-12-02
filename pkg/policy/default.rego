# The policy every workspace starts with.
#
# An environment belongs to every member unless an admin gave it the
# "restricted" label; then only the devices given its viewer or editor role
# can read it. Admins manage devices, roles and the policy, but may hand out
# an environment's roles only for environments they can read themselves.
package enbu

import rego.v1

roles := {
	"admin": {
		"scope": "workspace",
		"title": {"en": "Admin", "ja": "管理者"},
		"description": {
			"en": "Approves and removes devices, gives roles, and changes the policy.",
			"ja": "端末の承認と削除、ロールの付け外し、ポリシーの変更ができます。",
		},
	},
	"member": {
		"scope": "workspace",
		"title": {"en": "Member", "ja": "メンバー"},
		"description": {
			"en": "Reads and changes every environment that is not restricted.",
			"ja": "限定されていない環境をすべて見て変えられます。",
		},
	},
	"viewer": {
		"scope": "env",
		"title": {"en": "Viewer", "ja": "見るだけ"},
		"description": {
			"en": "Reads this environment but cannot change it.",
			"ja": "この環境を見られますが、変えられません。",
		},
	},
	"editor": {
		"scope": "env",
		"title": {"en": "Editor", "ja": "見る・変える"},
		"description": {
			"en": "Reads and changes this environment.",
			"ja": "この環境を見て変えられます。",
		},
	},
}

devices := {d.id | some d in input.roster.devices}

restricted(env) if "restricted" in env.labels

# The roles of the roster, indexed once so every rule below looks them up
# instead of scanning the bindings: a workspace of a thousand devices would
# otherwise take seconds to decide.
workspace_holders[role] contains b.device if {
	some b in input.roster.bindings
	not b.env
	role := b.role
}

env_holders[env_id][role] contains b.device if {
	some b in input.roster.bindings
	b.env
	env_id := b.env
	role := b.role
}

has(device, role) if device in workspace_holders[role]

admins := object.get(workspace_holders, "admin", set())

members := object.get(workspace_holders, "member", set())

env_role(role, env_id) := object.get(env_holders, [env_id, role], set())

has_env(device, role, env_id) if device in env_role(role, env_id)

# The devices that read or change an environment.
readers(env) := members | env_role("viewer", env.id) | env_role("editor", env.id) if not restricted(env)

readers(env) := env_role("viewer", env.id) | env_role("editor", env.id) if restricted(env)

writers(env) := members | env_role("editor", env.id) if not restricted(env)

writers(env) := env_role("editor", env.id) if restricted(env)

reads(device, env) if device in readers(env)

writes(device, env) if device in writers(env)

env_actions_of_writer := {"env.write", "env.rename", "env.delete"}

workspace_actions_of_admin := {"member.approve", "policy.change", "storage.migrate"}

grants contains {"device": d, "action": "env.read", "target": {"env": e.id}} if {
	some e in input.roster.envs
	some d in readers(e)
	d in devices
}

grants contains {"device": d, "action": a, "target": {"env": e.id}} if {
	some e in input.roster.envs
	some d in writers(e)
	d in devices
	some a in env_actions_of_writer
}

# An admin purges, compacts and relabels only environments they can change.
grants contains {"device": d, "action": a, "target": {"env": e.id}} if {
	some e in input.roster.envs
	some d in writers(e) & admins
	d in devices
	some a in {"env.purge", "history.compact", "env.configure"}
}

grants contains {"device": d, "action": "env.create", "target": {}} if {
	some d in members | admins
	d in devices
}

grants contains {"device": d, "action": a, "target": {}} if {
	some d in admins
	d in devices
	some a in workspace_actions_of_admin
}

grants contains {"device": d, "action": a, "target": {"device": t}} if {
	some d in admins
	d in devices
	some t in devices
	some a in {"member.remove", "member.rename"}
}

grants contains {"device": d, "action": a, "target": {"role": r}} if {
	some d in admins
	d in devices
	some r, role in roles
	role.scope == "workspace"
	some a in {"role.assign", "role.unassign"}
}

# An environment's roles are handed out only by an admin who can read it,
# which is also the only device that could hand over its key.
grants contains {"device": d, "action": a, "target": {"role": r, "env": e.id}} if {
	some e in input.roster.envs
	some d in readers(e) & admins
	d in devices
	some r, role in roles
	role.scope == "env"
	some a in {"role.assign", "role.unassign"}
}

# A change is allowed when, for each action it needs, one of its signers is
# allowed that action. It looks each grant up rather than testing membership
# with "in", which would list every grant first.
allow_change if {
	every req in input.change.required {
		some s in input.change.signers
		grants[{"device": s, "action": req.action, "target": req.target}]
	}
}
