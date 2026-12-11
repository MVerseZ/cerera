package backup_test

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"

	"github.com/cerera/config"
	"github.com/cerera/core/backup"
	"github.com/stretchr/testify/require"
)

func TestBackupRestoreRoundTrip(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()
	archivePath := filepath.Join(t.TempDir(), "node-backup.tar.gz")

	cfg, err := config.OpenConfig(filepath.Join(srcDir, config.ConfigFileName))
	require.NoError(t, err)
	require.NoError(t, cfg.ApplyDataDir(srcDir))
	require.NoError(t, cfg.WriteConfigToFile())

	chainFile := filepath.Join(srcDir, config.ChainFileName)
	require.NoError(t, os.WriteFile(chainFile, []byte(`{"hash":"genesis"}`+"\n"), 0o644))

	vaultDir := filepath.Join(srcDir, config.VaultDirName)
	require.NoError(t, os.MkdirAll(vaultDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(vaultDir, ".vault_keys"), []byte(`{"mnemonic":"abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about","passphrase":"NODE_PASS"}`), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(vaultDir, "account.bin"), []byte("demo"), 0o600))

	nodeKey := filepath.Join(srcDir, "node.pem")
	require.NoError(t, os.WriteFile(nodeKey, []byte("test-key"), 0o600))

	manifest, err := backup.Backup(srcDir, archivePath, nodeKey)
	require.NoError(t, err)
	require.Equal(t, 1, manifest.ChainBlocks)
	require.Contains(t, manifest.Includes, "nodekey.pem")

	restored, err := backup.Restore(archivePath, dstDir, false)
	require.NoError(t, err)
	require.Equal(t, manifest.ChainBlocks, restored.ChainBlocks)

	require.FileExists(t, filepath.Join(dstDir, config.ConfigFileName))
	require.FileExists(t, filepath.Join(dstDir, config.ChainFileName))
	require.FileExists(t, filepath.Join(dstDir, config.VaultDirName, ".vault_keys"))
	require.FileExists(t, filepath.Join(dstDir, config.VaultDirName, "account.bin"))
	require.FileExists(t, filepath.Join(dstDir, "nodekey.pem"))
}

func TestRestoreRejectsExistingWithoutForce(t *testing.T) {
	srcDir := t.TempDir()
	dstDir := t.TempDir()
	archivePath := filepath.Join(t.TempDir(), "node-backup.tar.gz")

	cfg, err := config.OpenConfig(filepath.Join(srcDir, config.ConfigFileName))
	require.NoError(t, err)
	require.NoError(t, cfg.ApplyDataDir(srcDir))
	require.NoError(t, cfg.WriteConfigToFile())
	require.NoError(t, os.WriteFile(filepath.Join(srcDir, config.ChainFileName), []byte("block\n"), 0o644))
	vaultDir := filepath.Join(srcDir, config.VaultDirName)
	require.NoError(t, os.MkdirAll(vaultDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(vaultDir, ".vault_keys"), []byte(`{"mnemonic":"abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about","passphrase":"NODE_PASS"}`), 0o600))

	_, err = backup.Backup(srcDir, archivePath, "")
	require.NoError(t, err)

	require.NoError(t, os.MkdirAll(dstDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dstDir, config.ConfigFileName), []byte("{}"), 0o644))

	_, err = backup.Restore(archivePath, dstDir, false)
	require.Error(t, err)

	_, err = backup.Restore(archivePath, dstDir, true)
	require.NoError(t, err)
}

func writeMaliciousArchive(t *testing.T, entries []tar.Header, bodies [][]byte) string {
	t.Helper()
	archivePath := filepath.Join(t.TempDir(), "malicious.tar.gz")
	f, err := os.Create(archivePath)
	require.NoError(t, err)
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for i, h := range entries {
		if (h.Typeflag == tar.TypeReg || h.Typeflag == tar.TypeRegA) && h.Size == 0 && i < len(bodies) {
			h.Size = int64(len(bodies[i]))
		}
		require.NoError(t, tw.WriteHeader(&h))
		if h.Size > 0 && i < len(bodies) {
			_, err := tw.Write(bodies[i])
			require.NoError(t, err)
		}
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	return archivePath
}

func TestRestoreRejectsZipSlipAndSymlinks(t *testing.T) {
	parent := t.TempDir()
	dstDir := filepath.Join(parent, "data")
	require.NoError(t, os.MkdirAll(dstDir, 0o700))

	cases := []struct {
		name string
		hdr  tar.Header
	}{
		{"parent traversal", tar.Header{Name: "../evil.txt", Typeflag: tar.TypeReg, Mode: 0o600, Size: 4}},
		{"nested traversal", tar.Header{Name: "vault/../../evil.txt", Typeflag: tar.TypeReg, Mode: 0o600, Size: 4}},
		{"windows traversal", tar.Header{Name: `..\evil.txt`, Typeflag: tar.TypeReg, Mode: 0o600, Size: 4}},
		{"absolute path", tar.Header{Name: "/tmp/evil.txt", Typeflag: tar.TypeReg, Mode: 0o600, Size: 4}},
		{"symlink entry", tar.Header{Name: "vault/link", Typeflag: tar.TypeSymlink, Linkname: "../evil.txt", Mode: 0o777}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			archive := writeMaliciousArchive(t, []tar.Header{tc.hdr}, [][]byte{[]byte("evil")})
			_, err := backup.Restore(archive, dstDir, false)
			require.Error(t, err)
			_, statErr := os.Stat(filepath.Join(parent, "evil.txt"))
			require.True(t, os.IsNotExist(statErr), "archive wrote outside destination directory")
		})
	}

	outside := t.TempDir()
	linkDir := filepath.Join(dstDir, config.VaultDirName)
	if err := os.Symlink(outside, linkDir); err == nil {
		archive := writeMaliciousArchive(t, []tar.Header{
			{Name: config.VaultDirName + "/pwned.txt", Typeflag: tar.TypeReg, Mode: 0o600, Size: 4},
		}, [][]byte{[]byte("evil")})
		_, err := backup.Restore(archive, dstDir, false)
		require.Error(t, err, "restore must not write through a symlink inside data dir")
		_, statErr := os.Stat(filepath.Join(outside, "pwned.txt"))
		require.True(t, os.IsNotExist(statErr))
	}
}
