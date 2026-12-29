package validate

import "slices"

type rule struct {
	IDs   []int
	Name  string
	Check func(*checkContext)
}

// Check runs inputRules, then modelRules, then storeRules; that order is
// diagnostic output order. IDs identify documentation rules.

// inputRules check service and deploy files before the model.
var inputRules = []rule{
	{[]int{45}, "container deploy keys", ruleContainerDeployKeys},
	{[]int{46}, "Service render roles", ruleServiceRenders},
}

// modelRules check the resolved inventory and its derivation. Keep this
// order when editing the list.
var modelRules = []rule{
	{[]int{1}, "Identifiers and universal network", ruleIdentifiers},
	{[]int{2, 26}, "Services, secrets and principals", ruleServicesSecretsAndPrincipals},
	{[]int{3, 20}, "Exports and device profiles", ruleExportsAndProfiles},
	{[]int{4, 9}, "Route references and unique instances", ruleRouteReferences},
	{[]int{5}, "Reserved port name", ruleReservedPort},
	{[]int{23}, "Runtime values", ruleRuntime},
	{[]int{49}, "Program limits", ruleLimits},
	{[]int{50}, "Installed programs", ruleInstalledPrograms},
	{[]int{51}, "When programs run", ruleRunTogether},
	{[]int{44}, "Node platform and download options", ruleNodeBuildOptions},
	{[]int{32}, "Container networks", ruleContainerNetworks},
	{[]int{48}, "Containers on a network", ruleNetworkJoins},
	{[]int{35}, "Service dials", ruleServiceDials},
	{[]int{36}, "Node filenames and account UIDs", ruleNodeFileAndAccount},
	{[]int{42, 43}, "Process declarations and members", ruleProcesses},
	{[]int{37}, "Link endpoints", ruleLinkEnds},
	{[]int{39}, "Exclusive link ports", ruleLinkPortExclusive},
	{[]int{40}, "Unambiguous links", ruleLinkUnambiguous},
	{[]int{34}, "Access sets", ruleAccessSets},
	{[]int{33}, "Route scopes", ruleRouteScopes},
	{[]int{24, 25}, "Deploy configuration and derived values", ruleDeployShape},
	{[]int{6}, "Access and owners", ruleAccessAndOwners},
	{[]int{7}, "Overrides", ruleOverrides},
	{[]int{21}, "Route identity endpoint", ruleRouteOwnsIdentity},
	{[]int{8}, "Route successors", ruleRouteSuccessors},
	{[]int{17}, "Name dispatch", ruleNamedDispatch},
	{[]int{22}, "Port dispatch", rulePortDispatch},
	{[]int{18}, "Unique published names", rulePublishedConflicts},
	{[]int{19, 52}, "Upstream needs", ruleUpstreamNeeds},
	{[]int{12}, "Carried credentials", ruleCarriedCredentials},
	{[]int{13}, "Distinct account names", ruleAccountNames},
	{[]int{14}, "Bind conflicts", ruleBindConflicts},
	{[]int{16}, "Previous secret age", rulePreviousAge},
	{[]int{27, 28, 29, 30}, "Networks, hosts and DNS", ruleNetworksHostsAndDNS},
	{[]int{31}, "Dial targets", ruleDialTargets},
	{[]int{47}, "Naming", ruleNaming},
}

// storeRules compare the secrets directory with what the model implies.
var storeRules = []rule{
	{[]int{15, 53}, "Secrets store", ruleSecretStore},
}

// registry is every rule in output order.
func registry() []rule { return slices.Concat(inputRules, modelRules, storeRules) }
