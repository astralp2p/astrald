package vfs

import (
	"time"

	"github.com/astralp2p/astral-go/astral/log"
)

const (
	defaultByteLimit  uint64 = 1 << 30
	defaultInodeLimit uint64 = 1_000_000
	defaultVFSLimit   uint64 = 16
)

// Config holds the settings of the vfs module.
//
// The three limits belong to an identity and cover all its VFSes together. Each is the value of an identity whose
// limit vfs.set_quota never set, and each falls back on its own. They are read when a limit is checked, so a new
// value holds for every such identity at once. 0 means no limit.
type Config struct {
	// ByteLimit is the byte limit of an identity: the sum of the usage of its VFSes.
	ByteLimit uint64 `yaml:"byte_limit"`

	// InodeLimit is the inode limit of an identity: the sum of the entries of its VFSes.
	InodeLimit uint64 `yaml:"inode_limit"`

	// VFSLimit is the number of VFSes an identity may hold, the one named vfsapi.DefaultName included.
	VFSLimit uint64 `yaml:"vfs_limit"`

	// DirectoryQuietTime is how long a VFS stays unchanged before the background compute stores its directories.
	DirectoryQuietTime time.Duration `yaml:"directory_quiet_time"`

	// DirectoryLongestWait is how long a VFS waits at most for the background compute, even while it keeps changing.
	DirectoryLongestWait time.Duration `yaml:"directory_longest_wait"`

	// DirectoryBucketSize is the token bucket of one VFS in bytes of directory objects.
	DirectoryBucketSize uint64 `yaml:"directory_bucket_size"`

	// DirectoryRefillRate refills the bucket of one VFS, in bytes per second.
	DirectoryRefillRate uint64 `yaml:"directory_refill_rate"`

	// DirectoryMinCharge is the least a background compute is charged for one directory object it stores.
	DirectoryMinCharge uint64 `yaml:"directory_min_charge"`

	// DirectoryNodeRate bounds the background computes of all VFSes together, in bytes per second.
	DirectoryNodeRate uint64 `yaml:"directory_node_rate"`

	// DirectorySweepInterval is how often the sweeper deletes replaced directory objects.
	DirectorySweepInterval time.Duration `yaml:"directory_sweep_interval"`

	// DirectoryGraceTime is how long a replaced directory object stays before the sweeper deletes it.
	DirectoryGraceTime time.Duration `yaml:"directory_grace_time"`

	// WatchInstanceLimit is how many vfs.watch queries may be open on one VFS.
	WatchInstanceLimit uint64 `yaml:"watch_instance_limit"`

	// WatchCallerLimit is how many of them one caller may hold open on a VFS of another identity.
	WatchCallerLimit uint64 `yaml:"watch_caller_limit"`

	// WatchLimit is how many watches one vfs.watch query may hold.
	WatchLimit uint64 `yaml:"watch_limit"`

	// WatchQueueLimit is how many unsent events, and how many unsent answers, one vfs.watch query may hold.
	WatchQueueLimit uint64 `yaml:"watch_queue_limit"`

	// WatchSendTimeout is how long one write to a vfs.watch caller may take before the query ends.
	WatchSendTimeout time.Duration `yaml:"watch_send_timeout"`
}

var defaultConfig = Config{
	ByteLimit:              defaultByteLimit,
	InodeLimit:             defaultInodeLimit,
	VFSLimit:               defaultVFSLimit,
	DirectoryQuietTime:     5 * time.Second,
	DirectoryLongestWait:   60 * time.Second,
	DirectoryBucketSize:    8 << 20,
	DirectoryRefillRate:    4 << 10,
	DirectoryMinCharge:     4 << 10,
	DirectoryNodeRate:      32 << 10,
	DirectorySweepInterval: 10 * time.Minute,
	DirectoryGraceTime:     time.Hour,
	WatchInstanceLimit:     128,
	WatchCallerLimit:       16,
	WatchLimit:             8192,
	WatchQueueLimit:        16384,
	WatchSendTimeout:       10 * time.Second,
}

// identityLimits returns the limits of an identity whose limits vfs.set_quota never set.
func (c *Config) identityLimits() identityLimits {
	return identityLimits{Bytes: c.ByteLimit, Inodes: c.InodeLimit, VFSes: c.VFSLimit}
}

// checkDirectoryValues replaces each directory value of 0 or below by its default, and a minimum charge above the
// bucket size by the defaults of both. Each replacement is logged.
//
// why: a zero rate or interval would stop the background compute or the sweeper.
// why: a minimum charge above the bucket would make every compute wait for a full bucket.
func (c *Config) checkDirectoryValues(l *log.Logger) {
	d := defaultConfig
	checkPositive(&c.DirectoryQuietTime, d.DirectoryQuietTime, "directory_quiet_time", l)
	checkPositive(&c.DirectoryLongestWait, d.DirectoryLongestWait, "directory_longest_wait", l)
	checkPositive(&c.DirectoryBucketSize, d.DirectoryBucketSize, "directory_bucket_size", l)
	checkPositive(&c.DirectoryRefillRate, d.DirectoryRefillRate, "directory_refill_rate", l)
	checkPositive(&c.DirectoryMinCharge, d.DirectoryMinCharge, "directory_min_charge", l)
	checkPositive(&c.DirectoryNodeRate, d.DirectoryNodeRate, "directory_node_rate", l)
	checkPositive(&c.DirectorySweepInterval, d.DirectorySweepInterval, "directory_sweep_interval", l)
	checkPositive(&c.DirectoryGraceTime, d.DirectoryGraceTime, "directory_grace_time", l)

	if c.DirectoryMinCharge > c.DirectoryBucketSize {
		l.Log("config directory_min_charge %v is above directory_bucket_size %v; both use their defaults",
			c.DirectoryMinCharge, c.DirectoryBucketSize)
		c.DirectoryMinCharge, c.DirectoryBucketSize = d.DirectoryMinCharge, d.DirectoryBucketSize
	}
}

// checkWatchValues replaces each watch value of 0 or below by its default. Each replacement is logged.
func (c *Config) checkWatchValues(l *log.Logger) {
	d := defaultConfig
	checkPositive(&c.WatchInstanceLimit, d.WatchInstanceLimit, "watch_instance_limit", l)
	checkPositive(&c.WatchCallerLimit, d.WatchCallerLimit, "watch_caller_limit", l)
	checkPositive(&c.WatchLimit, d.WatchLimit, "watch_limit", l)
	checkPositive(&c.WatchQueueLimit, d.WatchQueueLimit, "watch_queue_limit", l)
	checkPositive(&c.WatchSendTimeout, d.WatchSendTimeout, "watch_send_timeout", l)
}

// checkPositive replaces a value of 0 or below by its default and logs it.
func checkPositive[T ~int64 | ~uint64](v *T, def T, key string, l *log.Logger) {
	if *v > 0 {
		return
	}

	l.Log("config %v is %v; using the default %v", key, *v, def)
	*v = def
}
