#!/bin/sh
# Opens a window with the text from stdin and the title $1, for what fails in the background after a landing: nobody reads
# the log of a merge that looked fine. Used by post-merge.sh and by the hook of a rule set kept in a repository of its own.
MT_TITLE=$1
MT_TEXT=$(cat)
export MT_TITLE MT_TEXT MSYS2_ENV_CONV_EXCL='MT_TITLE;MT_TEXT' # neither is a path list to convert
# No button on purpose: the window may appear while someone is typing, and space or Enter would dismiss a message box
# unread. It stays in front until closed; the text can be selected to copy the command.
powershell.exe -NoProfile -NonInteractive -Command '
	Add-Type -AssemblyName System.Windows.Forms, System.Drawing
	$text = New-Object Windows.Forms.TextBox -Property @{ Multiline = $true; ReadOnly = $true; Dock = "Fill"; BorderStyle = "None"
		ScrollBars = "Vertical"; Font = (New-Object Drawing.Font "Segoe UI", 10); Text = $env:MT_TEXT -replace "\r?\n", "`r`n" }
	$text.Select(0, 0)
	$window = New-Object Windows.Forms.Form -Property @{ Text = $env:MT_TITLE; TopMost = $true
		Icon = [Drawing.SystemIcons]::Error; Width = 640; Height = 340; Padding = 14; StartPosition = "CenterScreen"; BackColor = $text.BackColor }
	$window.Controls.Add($text)
	[void]$window.ShowDialog()'
