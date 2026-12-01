package validate

type rule struct {
	IDs       []int
	Name      string
	Check     func(*checkContext)
	modelRule bool
}

// Registry order is diagnostic output order. IDs identify documentation
// rules. Keep this order when editing the list.
var rules = []rule{
	{[]int{45}, "Docker deploy keys", ruleDockerDeployKeys, false},
	{[]int{46}, "Service render roles", ruleServiceRenders, false},
	{[]int{1}, "Identifiers and universal network", ruleIdentifiers, true},
	{[]int{2, 26}, "Services, secrets and principals", ruleServicesSecretsAndPrincipals, true},
	{[]int{3, 20}, "Exports and device profiles", ruleExportsAndProfiles, true},
	{[]int{4, 9}, "Route references and unique instances", ruleRouteReferences, true},
	{[]int{5}, "Reserved port name", ruleReservedPort, true},
	{[]int{23}, "Runtime values", ruleRuntime, true},
	{[]int{44}, "Node platform and download options", ruleNodeBuildOptions, true},
	{[]int{32}, "Container networks", ruleContainerNetworks, true},
	{[]int{35}, "Service dials", ruleServiceDials, true},
	{[]int{36}, "Node filenames and account UIDs", ruleNodeFileAndAccount, true},
	{[]int{42, 43}, "Process declarations and members", ruleProcesses, true},
	{[]int{37}, "Link endpoints", ruleLinkEnds, true},
	{[]int{39}, "Exclusive link ports", ruleLinkPortExclusive, true},
	{[]int{40}, "Unambiguous links", ruleLinkUnambiguous, true},
	{[]int{34}, "Access sets", ruleAccessSets, true},
	{[]int{33}, "Route scopes", ruleRouteScopes, true},
	{[]int{24, 25}, "Deploy configuration and derived values", ruleDeployShape, true},
	{[]int{6}, "Access and owners", ruleAccessAndOwners, true},
	{[]int{7}, "Overrides", ruleOverrides, true},
	{[]int{21}, "Route identity endpoint", ruleRouteOwnsIdentity, true},
	{[]int{8}, "Route successors", ruleRouteSuccessors, true},
	{[]int{17}, "Name dispatch", ruleNamedDispatch, true},
	{[]int{22}, "Port dispatch", rulePortDispatch, true},
	{[]int{18}, "Unique published names", rulePublishedConflicts, true},
	{[]int{19}, "Shared secrets", ruleSharedSecrets, true},
	{[]int{12}, "Carried credentials", ruleCarriedCredentials, true},
	{[]int{13}, "Distinct account names", ruleAccountNames, true},
	{[]int{14}, "Bind conflicts", ruleBindConflicts, true},
	{[]int{16}, "Previous secret age", rulePreviousAge, true},
	{[]int{27, 28, 29, 30}, "Networks, hosts and DNS", ruleNetworksHostsAndDNS, true},
	{[]int{31}, "Dial targets", ruleDialTargets, true},
	{[]int{15}, "Secrets store", ruleSecretStore, false},
}
