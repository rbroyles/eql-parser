EQ Legends DPS - quick start
============================

A live damage meter and fight history for EverQuest Legends. It reads the
game's log file on your computer; nothing is sent anywhere.


1. TURN ON LOGGING IN THE GAME

   In game, type:   /log on
   The game writes your log to the Logs folder inside your EverQuest Legends
   install, named like  eqlog_YourName_server.txt


2. START IT

   Put eql-dps.exe anywhere you like and double-click it.

   The first time, Windows may say "Windows protected your PC" because the
   program isn't signed. Click "More info", then "Run anyway".
   (If your antivirus blocks it, you'll need to allow it.)

   A black window opens. That's the program running: keep it open while you
   use the meter, and close it when you're done.

   Your browser opens the dashboard at  http://localhost:8085
   (If it doesn't, open that address yourself.)


3. PICK YOUR LOG FILE

   Click "Browse..." at the top right, go to your EverQuest Legends folder,
   then Logs, and click your eqlog_YourName_server.txt file.

   Your character name is read from the file name. The whole log is read
   first (big logs take a few seconds), then the meter follows it live.
   Next time you start, the same log opens on its own.


4. USING IT

   - Clear or Start: begin a fresh live count. In Auto-Split mode the totals
     start over with each new fight.
   - Encounters: every fight in your log. Click one to see just that fight;
     click it again to go back. The search box finds fights by mob name.
   - A skull means you died in that fight. Click the fight to see what hit
     you in your last 15 seconds.
   - Loadout: set your classes, weapon and level. Fights from then on are
     tagged with it, and Personal bests are kept per loadout.
   - Target button on a party row: use it when a named mob shows up as a
     player. It's remembered.
   - Every panel can be collapsed or moved with the buttons on its title.
   - The (i) button next to the title explains everything else.


WHERE YOUR SETTINGS ARE KEPT

   C:\Users\<you>\AppData\Roaming\eql-dps
   (paste  %AppData%\eql-dps  into the File Explorer address bar)

   loadouts.json there holds your loadouts and fight tags. It can't be rebuilt
   from the log, so copy it somewhere safe now and then.


TROUBLESHOOTING

   "the port is already in use": the meter is probably already running.
   Look for its black window on the taskbar.

   Nothing shows up: check logging is on (/log on) and that you picked the
   eqlog file for the character you're playing.
