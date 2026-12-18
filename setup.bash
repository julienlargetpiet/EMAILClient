sudo chown -R root:emailclient /var/www/EMAILClient

sudo chmod 750 /var/www/EMAILClient
sudo chmod 750 /var/www/EMAILClient/emailclient
sudo chmod 640 /var/www/EMAILClient/.env

sudo install -d \
    -o emailclient \
    -g emailclient \
    -m 700 \
    /var/lib/emailclient

