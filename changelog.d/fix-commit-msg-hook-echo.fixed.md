- The commit-msg hooks read a commit message with a backslash correctly: a
  signed commit whose message contains `\c`, such as `C:\srv\compose.yaml`, is
  no longer refused on Debian and Ubuntu, and `\n` in a message no longer makes
  it count as a merge or a signed-off commit
  ([#1039](https://github.com/lufox-digital/ofelia/issues/1039)).
