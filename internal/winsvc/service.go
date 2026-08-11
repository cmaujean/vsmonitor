package winsvc

// Identifiers shared by every platform so help text and error messages can
// name the service without a build tag.
const (
	// Name is the service name used by sc.exe and the service manager.
	Name = "vsmonitor"

	// DisplayName is what appears in services.msc.
	DisplayName = "Vintage Story Server Monitor"

	// Description explains the service in services.msc.
	Description = "Reports the status of a Vintage Story server to Discord."
)

// Commands are the valid values of the -service flag.
var Commands = []string{"install", "uninstall", "start", "stop", "status"}
